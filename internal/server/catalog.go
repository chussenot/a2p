package server

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

// catalogPrefix is the path of the catalog, which is not an operation of the capability: no
// UCP-Agent header, no envelope, and a version of its own (docs/catalog/v1).
const catalogPrefix = "/catalog/v1"

// catalog answers readers (ADR-0017). It has the database, and of the modules only what they say
// without a call: no way to GitLab or Kubernetes, so that no answer of it can cost them a call, and no
// way to write.
type catalog struct {
	database      *pgxpool.Pool
	modules       spoken
	databaseLimit time.Duration // for the database to answer
	turns         chan struct{} // one for each call that may use the database at once
}

// spoken is what the registry of modules says without a call.
type spoken interface {
	Describe(kind string) runplane.Description
	Engine(module string) string
	Connection(w capacity.Way, o runplane.Order) *runplane.Connection
}

// catalogTurns leaves most connections of the pool to the agents, whatever readers ask.
const catalogTurns = 2

// routes adds the two operations: GET only. Every other method is refused by methods, before
// the token is looked at, and every other path by the mux.
func (c *catalog) routes(mux *http.ServeMux) {
	mux.Handle(catalogPrefix+"/capacities", methods{http.MethodGet: c.read(c.capacities)})
	mux.Handle(catalogPrefix+"/kinds", methods{http.MethodGet: c.read(c.kinds)})
}

var (
	errNoReader           = &ucp.Error{Status: http.StatusUnauthorized, Code: "unauthorized", Content: "A valid bearer token of a reader is required."}
	errCatalogUnavailable = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Content: "The database did not answer. Try again."}
)

// read finds the reader of the token, among the credentials of readers only, and then runs f:
// both in one transaction that PostgreSQL holds read-only. The token comes before the
// parameters, and a call without one is refused without the database.
func (c *catalog) read(f func(context.Context, pgx.Tx, url.Values) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		called := r.Context().Value(callKey{}).(*call)
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			writeCatalogError(w, errNoReader)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), c.databaseLimit)
		defer cancel()
		select {
		case c.turns <- struct{}{}:
			defer func() { <-c.turns }()
		case <-ctx.Done():
			called.log.Warn("catalog", "error", "too many calls of readers at once")
			writeCatalogError(w, errCatalogUnavailable)
			return
		}
		var body any
		err := store.AsReader(ctx, c.database, token, func(reader *store.Reader, tx pgx.Tx) error {
			called.reader = reader.Name
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				return invalidRequest("The query is not well formed.")
			}
			body, err = f(ctx, tx, query)
			return err
		})
		refused, answered := errors.AsType[*pgconn.PgError](err)
		invalid, _ := errors.AsType[*ucp.Error](err)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, body)
		case errors.Is(err, store.ErrUnauthenticated):
			writeCatalogError(w, errNoReader)
		case invalid != nil:
			writeCatalogError(w, invalid)
		// PostgreSQL refused a statement: not its connections (08), its resources (53) or its operator (57).
		case answered && !strings.HasPrefix(refused.Code, "08") && !strings.HasPrefix(refused.Code, "53") && !strings.HasPrefix(refused.Code, "57"):
			called.log.Error("database", "error", err.Error())
			writeCatalogError(w, errInternal)
		default:
			called.log.Warn("database", "error", err.Error())
			writeCatalogError(w, errCatalogUnavailable)
		}
	}
}

// writeCatalogError is writeError without Retry-After: the catalog promises none.
func writeCatalogError(w http.ResponseWriter, e *ucp.Error) {
	if e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeJSON(w, e.Status, map[string]string{"code": e.Code, "content": e.Content})
}

type catalogKind struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Provisioner string `json:"provisioner"`
	Attachable  bool   `json:"attachable"`
}

// kinds gives every kind that can be made, whatever an agent may request.
func (c *catalog) kinds(context.Context, pgx.Tx, url.Values) (any, error) {
	kinds := []catalogKind{}
	for _, k := range capacity.Kinds() {
		engine := c.modules.Describe(k.Name).Engine
		if engine == "" { // nobody offers it
			continue
		}
		kinds = append(kinds, catalogKind{k.Name, k.Description, engine, k.ConnectsBy == "attachment"})
	}
	return map[string]any{"kinds": kinds}, nil
}

type catalogOwner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// catalogEntry is a Capacity of the catalog (docs/catalog/v1/catalog.json).
type catalogEntry struct {
	ID           string              `json:"id"`
	Kind         string              `json:"kind"`
	Name         string              `json:"name"`
	Owner        catalogOwner        `json:"owner"`
	Provisioner  string              `json:"provisioner"`
	Parameters   capacity.Parameters `json:"parameters"`
	Phase        string              `json:"phase"`
	Reason       string              `json:"reason"`
	ObservedAt   string              `json:"observed_at,omitempty"`
	OnMain       bool                `json:"on_main"`
	Connection   any                 `json:"connection,omitempty"`
	DependsOn    []string            `json:"depends_on"`
	MergeRequest string              `json:"merge_request,omitempty"`
}

const (
	catalogLimit    = 100
	catalogMaxLimit = 500
)

// capacities gives one page of the living Capacities of every agent. The cursor is the
// id of the last one of the page before, so that a traversal gives an id once at most.
func (c *catalog) capacities(ctx context.Context, tx pgx.Tx, q url.Values) (any, error) {
	limit, kind, name := catalogLimit, "", ""
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > catalogMaxLimit {
			return nil, invalidRequest("limit must be a whole number from 1 to %d.", catalogMaxLimit)
		}
		limit = n
	}
	if q.Has("after") {
		id, err := base64.RawURLEncoding.DecodeString(q.Get("after"))
		var found bool
		// The name of a kind has the form of the name of a Capacity. The kind can be gone since.
		if kind, name, found = strings.Cut(string(id), "."); err != nil || !found || !capacity.ValidName(kind) || !capacity.ValidName(name) {
			return nil, invalidRequest("after must be the next of the page before.")
		}
	}
	living, err := store.CatalogPage(ctx, tx, kind, name, limit+1)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if len(living) > limit {
		living = living[:limit]
		last := living[limit-1]
		body["next"] = base64.RawURLEncoding.EncodeToString([]byte(capacity.ID(last.Kind, last.Name)))
	}
	entries := []catalogEntry{}
	for i := range living {
		if e, listed := c.entryOf(&living[i]); listed {
			entries = append(entries, e)
		}
	}
	body["capacities"] = entries
	return body, nil
}

// entryOf says of a living Capacity what an inspection says to its owner, whatever version
// that owner negotiated: the same parameters, phase and reason, in the words of 2026-12-25, which has
// the engine and the connections of the schemas of the catalog. What such an inspection answers not_found is not listed.
func (c *catalog) entryOf(o *store.Observed) (catalogEntry, bool) {
	k := capacity.Lookup(o.Kind)
	if k == nil || len(o.Requests) == 0 {
		return catalogEntry{}, false
	}
	onMain, parameters := lastSeen(o)
	if onMain && parameters == nil {
		return catalogEntry{}, false
	}
	e := catalogEntry{
		ID: capacity.ID(k.Name, o.Name), Kind: k.Name, Name: o.Name, Owner: catalogOwner{o.AgentID, o.AgentName}, Provisioner: c.modules.Engine(o.Module),
		Parameters: parameters, OnMain: onMain, Connection: connectionOf(ucp.Version20261225, c.modules, k, o, parameters), DependsOn: []string{},
		MergeRequest: o.Latest().MergeRequestURL,
	}
	e.Phase, e.Reason = phaseOf(o)
	if e.Phase == "released" { // though a request of it is still open
		return catalogEntry{}, false
	}
	if e.Parameters == nil { // always an object
		e.Parameters = capacity.Parameters{}
	}
	if o.Seen != nil { // else nobody has looked yet
		e.ObservedAt = timestamp(o.TrueAt())
	}
	for _, named := range k.References(parameters) {
		if named.Kind != nil && capacity.ValidName(named.Name) {
			e.DependsOn = append(e.DependsOn, capacity.ID(named.Kind.Name, named.Name))
		}
	}
	return e, true
}
