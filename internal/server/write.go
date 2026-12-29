package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
	"github.com/chussenot/a2p/internal/upstream"
)

var (
	keyPattern = regexp.MustCompile(`^[\x20-\x7e]{22,255}$`)

	errForbidden = &ucp.Error{Status: http.StatusForbidden, Code: "forbidden", Content: "Your policy does not allow this kind."}
	errKeyReused = &ucp.Error{Status: http.StatusConflict, Code: "idempotency_key_reused", Content: "This idempotency key was used for another request."}
	errOutcome   = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Content: "Recorded. Repeat it with the same key for the receipt."}
	errUnsure    = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Content: "The request may be recorded. Repeat it with the same key."}
	errNoReceipt = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Content: "Merged, but GitLab has no merge request for the receipt. Inspect the Capacity instead."}
	errForeign   = &ucp.Error{Status: http.StatusBadGateway, Code: "upstream_refused", Content: "GitLab did not accept the request, and the server cannot tell why."}
	errBusy      = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable", Content: "Other requests change the same Capacity. Try again."}
)

// write is a request to change something.
type write struct {
	request
	action      string
	kind        *capacity.Kind
	name        string
	raw         map[string]json.RawMessage
	parameters  capacity.Parameters
	key         string
	fingerprint []byte
}

// audited logs who asked for what, and what became of it.
func (s *Server) audited(r request, action string, subject *string, f func() (*store.Request, bool, error)) (answer, error) {
	submitted, replayed, err := f()
	id := shortened(*subject)
	if err != nil {
		r.log.Info("write", "action", action, "capacity", id, "outcome", codeOf(err))
		return answer{}, err
	}
	outcome := "submitted"
	if replayed {
		outcome = "replayed"
	}
	r.log.Info("write", "action", action, "capacity", id, "outcome", outcome, "merge_request", submitted.MergeRequest)
	return receipt(submitted), nil
}

// codeOf is the code the agent gets for an error.
func codeOf(err error) string {
	var business *outcome
	var protocol *ucp.Error
	switch {
	case errors.Is(err, ucp.ErrIncompatible):
		return "capabilities_incompatible"
	case errors.As(err, &business):
		return business.code
	case errors.As(err, &protocol):
		return protocol.Code
	case errors.Is(err, upstream.ErrUnavailable):
		return "upstream_unavailable"
	}
	return "upstream_refused"
}

// shortened limits in a log line what was not validated yet.
func shortened(id string) string {
	if len(id) > 100 {
		return id[:100] + "..."
	}
	return id
}

// receipt holds only what never changes, so that a replay gets the same bytes.
func receipt(r *store.Request) answer {
	message := "Submitted for review. Nothing is provisioned until the merge request is merged."
	switch r.Action {
	case capacity.Change:
		message = "Submitted for review. Nothing changes until the merge request is merged."
	case capacity.Release:
		message = "Submitted for review. Nothing is removed until the merge request is merged."
	}
	id := capacity.ID(r.Kind, r.Name)
	receipt := map[string]any{
		"id": id, "action": r.Action, "message": message,
		"change": map[string]any{"number": r.MergeRequest, "url": r.MergeRequestURL, "submitted_at": timestamp(*r.SubmittedAt)},
	}
	if r.Parameters != nil {
		receipt["parameters"] = r.Parameters
	}
	return answer{http.StatusAccepted, prefix + "/capacities/" + id, map[string]any{"receipt": receipt}}
}

// begin checks what every write has: a key, and a body with exactly these fields.
func begin(r request, action string, optional bool, names ...string) (*write, map[string]json.RawMessage, error) {
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !keyPattern.MatchString(key) {
		return nil, nil, invalidRequest("Idempotency-Key must have 22 to 255 printable ASCII characters.")
	}
	body, err := readBody(r, optional)
	if err != nil {
		return nil, nil, err
	}
	w := &write{
		request: r, action: action,
		key: key, fingerprint: unhex(capacity.Fingerprint(r.Method, r.URL.Path, body)),
	}
	if len(body) == 0 && optional {
		return w, nil, nil
	}
	object, err := fields(body, names...)
	return w, object, err
}

func (w *write) readParameters(object map[string]json.RawMessage) error {
	if json.Unmarshal(object["parameters"], &w.raw) != nil || w.raw == nil {
		return invalid(capacity.Problem{Path: "$.parameters", Content: "parameters must be an object"})
	}
	return nil
}

func (s *Server) create(ctx context.Context, r request) (answer, error) {
	id := ""
	return s.audited(r, capacity.Create, &id, func() (*store.Request, bool, error) {
		w, object, err := begin(r, capacity.Create, false, "kind", "name", "parameters")
		if err != nil {
			return nil, false, err
		}
		var kind string
		for field, into := range map[string]*string{"kind": &kind, "name": &w.name} {
			if json.Unmarshal(object[field], into) != nil || string(object[field]) == "null" {
				return nil, false, invalid(capacity.Problem{Path: "$." + field, Content: field + " must be a string"})
			}
		}
		id = capacity.ID(kind, w.name)
		if err := w.readParameters(object); err != nil {
			return nil, false, err
		}
		if w.kind = r.kind(kind); w.kind == nil {
			return nil, false, errForbidden
		}
		if !capacity.ValidName(w.name) {
			return nil, false, invalid(capacity.Problem{Path: "$.name", Content: "name must have 1 to 40 lower-case letters, digits and hyphens, start with a letter and not end with a hyphen"})
		}
		return s.submit(ctx, w)
	})
}

func (s *Server) change(ctx context.Context, r request) (answer, error) {
	return s.existing(ctx, r, capacity.Change)
}

func (s *Server) release(ctx context.Context, r request) (answer, error) {
	return s.existing(ctx, r, capacity.Release)
}

// existing submits a change or a release of the Capacity in the path.
func (s *Server) existing(ctx context.Context, r request, action string) (answer, error) {
	id := r.PathValue("id")
	return s.audited(r, action, &id, func() (*store.Request, bool, error) {
		var w *write
		var err error
		if action == capacity.Release {
			w, _, err = begin(r, action, true)
		} else {
			var object map[string]json.RawMessage
			if w, object, err = begin(r, action, false, "parameters"); err == nil {
				err = w.readParameters(object)
			}
		}
		if err != nil {
			return nil, false, err
		}
		kind, _, _ := strings.Cut(id, ".")
		if r.kind(kind) == nil {
			return nil, false, errForbidden
		}
		if w.kind, w.name = capacity.ParseID(id); w.kind == nil {
			return nil, false, errNotFound
		}
		return s.submit(ctx, w)
	})
}

// submit turns a request into one merge request, or finds the one it already became.
func (s *Server) submit(ctx context.Context, w *write) (*store.Request, bool, error) {
	for first := true; ; first = false {
		r, accepted, err := s.accept(ctx, w)
		if err != nil {
			return nil, false, err
		}
		if accepted {
			s.deliver(ctx, w.log, r)
		} else {
			s.complete(ctx, w, r)
		}
		switch {
		case r.MergeRequest != 0:
			return r, !accepted, nil
		case r.Status == store.Queued:
			return nil, false, errOutcome
		case r.Status != store.NotSubmitted:
			return nil, false, errNoReceipt
		case !accepted || !first || r.Reason != mainChanged:
			return nil, false, errForeign
		}
		// The owner changed main since the checks: they are made once more.
	}
}

// complete makes an attempt for a request that is still queued, once nobody else is at it.
func (s *Server) complete(ctx context.Context, w *write, r *store.Request) {
	for r.Status == store.Queued {
		leased, err := store.Lease(ctx, s.database, int64(s.config.GitLab.ProjectID), r.ID, s.modules.Ways())
		if err != nil {
			w.log.Warn("upstream", "error", databaseError(err).Error())
			return
		}
		if leased != nil {
			*r = *leased
			s.deliver(ctx, w.log, r)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
		now, err := w.replay(ctx, s)
		switch {
		case err != nil:
			w.log.Warn("upstream", "error", err.Error())
			return
		case now == nil:
			r.Status = store.NotSubmitted
			return
		}
		*r = *now
	}
}

// replay returns the request that already has this key, or nil.
func (w *write) replay(ctx context.Context, s *Server) (*store.Request, error) {
	r, err := store.Replay(ctx, s.database, w.agent.ID, w.digests(), w.fingerprint)
	return r, databaseError(err)
}

// digests are those of the key: the one that is recorded, and that of before the registry.
func (w *write) digests() [][]byte {
	return [][]byte{unhex(capacity.RequestDigest(w.agent.ID, w.key)), unhex(capacity.RequestDigest(w.agent.Name, w.key))}
}

func unhex(digest string) []byte {
	b, _ := hex.DecodeString(digest)
	return b
}

// accept records the request once every check passed, or finds the one that has its key.
func (s *Server) accept(ctx context.Context, w *write) (*store.Request, bool, error) {
	settled := false
	for range 5 {
		r, accepted, err := s.check(ctx, w)
		refused, isRefused := errors.AsType[*store.Refused](err)
		switch {
		case isRefused:
			// It can rest on a request that the owner decided a moment ago.
			if !settled && len(refused.Open) > 0 {
				settled = true
				decided, err := s.settle(ctx, w.log, refused.Open)
				if err != nil {
					return nil, false, err
				}
				if decided {
					continue
				}
			}
			return nil, false, w.refusal(refused)
		case errors.Is(err, store.ErrAgentChanged):
			if w.agent, err = s.admit(w.Request, w.call); err != nil {
				return nil, false, err
			}
			if !w.kind.In(w.call.version) { // the profile was read again, and has a former version now
				return nil, false, errForbidden
			}
		case errors.Is(err, store.ErrReadAgain):
		case errors.Is(err, store.ErrKeyReused):
			return nil, false, errKeyReused
		case errors.Is(err, store.ErrOutcomeUnknown):
			w.log.Warn("upstream", "error", err.Error())
			return nil, false, errUnsure
		default:
			return r, accepted, err
		}
	}
	return nil, false, errBusy
}

// check reads the registry, then what GitLab and the provider say, in the order of the design:
// the store refuses what changed since.
func (s *Server) check(ctx context.Context, w *write) (*store.Request, bool, error) {
	if r, err := w.replay(ctx, s); r != nil || err != nil {
		return r, false, err
	}
	// A server that runs with a former configuration would look for the Capacity, and write its file, for another place.
	if err := store.CheckPlacements(ctx, s.database, s.modules.Placements); err != nil {
		return nil, false, databaseError(err)
	}
	latest, err := store.LatestRequest(ctx, s.database, w.kind.Name, w.name)
	if err != nil {
		return nil, false, databaseError(err)
	}
	a := store.Acceptance{
		Agent: w.agent, Kind: w.kind.Name, Name: w.name, Action: w.action,
		Keys: w.digests(), Fingerprint: w.fingerprint, CorrelationID: w.call.id, ProjectID: int64(s.config.GitLab.ProjectID), Seen: latest,
	}
	if w.action != capacity.Release {
		if err := s.checkPolicy(w, latest); err != nil {
			return nil, false, err
		}
		a.Parameters = w.parameters
	}
	if w.action == capacity.Create {
		if err := s.place(ctx, w, &a); err != nil {
			return nil, false, err
		}
	}
	if w.action != capacity.Create && (latest == nil || latest.AgentID != w.agent.ID) {
		former, err := store.OwnCapacity(ctx, s.database, w.agent.ID, w.kind.Name, w.name)
		if err != nil {
			return nil, false, databaseError(err)
		}
		if former != nil && former.EndedAt != nil && former.Phase == capacity.Released {
			return nil, false, errReleased
		}
		return nil, false, errNotFound
	}
	t := targetOf(w.kind, w.name, latest)
	if latest != nil && !s.modules.Reads(t.way) { // also for a creation: whether the name is free, nobody can say here
		return nil, false, errUnreadable
	}
	way := capacity.Way{Module: a.Module, Format: a.Format, Placement: a.Placement.Name} // of a creation
	if latest == nil {
		t.way = way
	}
	if t.state != capacity.Open { // the store refuses an open one, whatever main has
		if err := s.readFile(ctx, w.log, t); err != nil {
			return nil, false, err
		}
		if w.action == capacity.Create {
			if a.NameIsFree, err = s.nameIsFree(ctx, w, t, way); err != nil {
				return nil, false, err
			}
		} else if err := w.checkFile(t); err != nil {
			return nil, false, err
		} else {
			a.Previous, a.Settings = t.parameters, t.settings
		}
	}
	r, accepted, err := store.Accept(ctx, s.database, a)
	return r, accepted, databaseError(err)
}

// place decides how and where a creation is made: by the offering of what the agent asks for, in the first of
// its placements that the policy lists, or where the service is that it names. The transaction finds out when
// the policy, or one of the references, is not the same any more.
func (s *Server) place(ctx context.Context, w *write, a *store.Acceptance) error {
	named, err := s.checkReferences(ctx, w, a)
	if err != nil {
		return err
	}
	service, namespace := named["service"], named["namespace"]
	var offering capacity.Offering
	var offered bool
	if service != nil {
		offering, offered = s.modules.At(w.kind, service.Module, service.Placement)
		a.Placement = s.modules.Placements[service.Placement]
	} else {
		plan, _ := w.parameters["plan"].(string)
		offering, a.Placement, offered = s.modules.Choose(w.kind, plan, w.agent.Policy)
	}
	if !offered { // a kind without plans: checkPolicy has seen those of the others
		return errForbidden
	}
	if namespace != nil && s.modules.Placements[namespace.Placement].Cluster != a.Placement.Cluster {
		return invalid(capacity.Problem{Path: "$.parameters.namespace", Content: "the service cannot be used from this namespace, which is in another cluster"})
	}
	if refuses := w.kind.On(a.Placement.Provider).Refuses; refuses != nil {
		if problems := refuses(w.name, w.parameters); len(problems) > 0 {
			return invalid(problems...)
		}
	}
	way := s.modules.Way(offering, a.Placement.Name)
	if a.Module, a.Format = way.Module, way.Format; !offering.Declared {
		return nil
	}
	a.Settings = &capacity.Settings{Offering: offering.Settings, Placement: a.Placement.Modules[offering.Module]}
	if service != nil {
		a.Settings.Service = service.CapacityUID
	}
	return nil
}

// checkReferences reads on main the files of what a creation names, as the file of a Capacity
// that is changed is read: each must be there, with the id of the agent as its owner. It comes
// after the policy and before the name's availability, and the store asks the registry in the
// transaction. The first refusal alone is reported. It returns the latest request of each, by the parameter.
func (s *Server) checkReferences(ctx context.Context, w *write, a *store.Acceptance) (map[string]*store.Request, error) {
	a.Named = map[string]string{}
	named := map[string]*store.Request{}
	for _, reference := range w.kind.References(w.parameters) {
		latest, err := store.LatestRequest(ctx, s.database, reference.Kind.Name, reference.Name)
		if err != nil {
			return nil, databaseError(err)
		}
		if latest == nil { // whatever main has: there is no id of it
			return nil, notYours(reference.Parameter)
		}
		// A file that is not one of a Capacity has no owner.
		t := targetOf(reference.Kind, reference.Name, latest)
		if err := s.readFile(ctx, w.log, t); err != nil {
			return nil, err
		}
		if t.owner != w.agent.ID || t.parameters == nil { // the file can be of another Capacity of the agent
			return nil, notYours(reference.Parameter)
		}
		a.Named[reference.Parameter], named[reference.Parameter] = latest.CapacityUID, latest
	}
	return named, nil
}

// notYours refuses what an attachment names: one message whether it does not exist, is another
// agent's, is not merged or is being released, so that an agent learns nothing of what is not
// its own.
func notYours(parameter string) *outcome {
	return invalid(capacity.Problem{Path: "$.parameters." + parameter,
		Content: parameter + " must name a Capacity of yours that is merged and has no release under way"})
}

// namedByOthers says why a release is refused to an agent for whose version of the capability the kinds do not
// exist that it rests on.
const namedByOthers = "Other Capacities name this one: release them first. A profile that declares a later version sees them."

// inUse refuses a release because of these Capacities. A version reads of those whose kind it has, and that there
// are others.
func inUse(version string, users []string) *outcome {
	what, content := "attachments", namedByOthers
	var seen []string
	for _, id := range users {
		if k, _ := capacity.ParseID(id); k.In(version) {
			seen = append(seen, id)
			if k != capacity.Attachment {
				what = "Capacities"
			}
		}
	}
	if len(seen) > 0 {
		content = fmt.Sprintf("These %s name it: %s. Release them first.", what, strings.Join(seen, ", "))
		if others := len(users) - len(seen); others > 0 {
			content += fmt.Sprintf(" Others that name it: %d. A profile that declares a later version sees them.", others)
		}
	}
	o := refuse(store.InUse, "%s", content)
	o.former = namedByOthers
	return o
}

var errReleased = refuse("already_released", "This Capacity is released or being released.")

func (w *write) checkFile(t *target) error {
	switch {
	case !t.onMain:
		return errReleased
	case t.parameters == nil: // the owner wrote something else in its place
		return errNotFound
	case w.action == capacity.Change && maps.Equal(w.parameters, t.parameters):
		return refuse("no_change", "The parameters are already those of the Capacity.")
	case w.action == capacity.Change:
		// After the policy, which allowed the new values: here the change is compared with main.
		if problems := w.kind.ChangesImmutable(t.parameters, w.parameters); len(problems) > 0 {
			return invalid(problems...)
		}
	}
	return nil
}

func (w *write) refusal(r *store.Refused) error {
	switch r.Reason {
	case store.NameUnavailable:
		return refuse(r.Reason, "The name %s is in use, or not yet free again.", w.name)
	case store.LimitExceeded:
		return refuse(r.Reason, "You may have %d of the kind %s at a time. One that you release counts until it is released.", *w.agent.Policy.Kinds[w.kind.Name].MaxCapacities, w.kind.Name)
	case store.TooManyChanges:
		return refuse(r.Reason, "You have %d open changes, and may have %d.", len(r.Open), w.agent.Policy.MaxOpenChanges)
	case store.ChangeInProgress:
		if open := r.Open[0]; open.MergeRequest != 0 {
			return refuse(r.Reason, "The merge request %d of this Capacity is open: %s", open.MergeRequest, open.MergeRequestURL)
		}
		return refuse(r.Reason, "A request for this Capacity is being submitted.")
	case store.InUse:
		return inUse(w.call.version, r.Users)
	case store.InvalidParameters:
		if len(r.Users) > 0 {
			return invalid(capacity.Problem{Path: "$.parameters." + r.Parameter,
				Content: fmt.Sprintf("%s %s: %s", r.Parameter, w.kind.Taken, strings.Join(r.Users, ", "))})
		}
		return notYours(r.Parameter)
	}
	return errNotFound
}

func (s *Server) checkPolicy(w *write, latest *store.Request) error {
	policy, ok := w.agent.Policy.Kinds[w.kind.Name]
	if !ok {
		return errForbidden
	}
	version := w.call.version
	plans, values := s.modules.Plans(w.kind), policy.Values
	if w.action == capacity.Create {
		values = map[string][]string{}
		maps.Copy(values, policy.Values)
		offered, ok := s.modules.Parameters(w.kind, w.agent.Policy)
		if !ok && w.kind.Declared { // nobody offers it to this agent, so that its list does not have it either
			return errForbidden
		}
		for _, p := range offered {
			if p.Name == "plan" { // those in a placement that the policy opens
				values[p.Name] = p.Values
			}
		}
	} else if latest != nil && latest.AgentID == w.agent.ID { // a plan that nobody offers any more is still that of what exists
		former := targetOf(w.kind, w.name, latest).parameters
		plan, _ := former["plan"].(string)
		plans = append(plans, plan)
		var service string
		if json.Unmarshal(w.raw["service"], &service) == nil && former["service"] == service {
			version = "" // it keeps its service, though that can be of a later kind
		}
	}
	parameters, problems := w.kind.Check(version, w.raw, plans...)
	if len(problems) == 0 && w.action == capacity.Create {
		problems = w.kind.CheckName(w.name, parameters)
	}
	if len(problems) > 0 {
		return invalid(problems...)
	}
	w.parameters = parameters
	if problems := append(w.kind.OverLimit(parameters, policy.Max), w.kind.NotAllowed(parameters, values)...); len(problems) > 0 {
		return refuseAll("limit_exceeded", problems)
	}
	return nil
}

// nameIsFree keeps a name from passing to an agent with what is left under it. It is taken by a file of the
// kind in any placement, and by what the last Capacity of this name left where that one was. Where the new one will
// be, nothing may have its name either.
func (s *Server) nameIsFree(ctx context.Context, w *write, t *target, way capacity.Way) (bool, error) {
	if t.onMain {
		return false, nil
	}
	for _, d := range s.modules.Directories(w.kind) {
		if d.Way == t.way { // that one was read
			continue
		}
		if _, there, err := s.gitlab.File(ctx, s.modules.Named(d.Module).File(s.modules.Order(w.kind, w.name, d.Way))); there || err != nil {
			return false, err
		}
	}
	places := []*target{t}
	if t.way != way {
		elsewhere := targetOf(w.kind, w.name, nil)
		elsewhere.way = way
		places = append(places, elsewhere)
	}
	for _, place := range places {
		f, err := s.facts(ctx, w.log, place)
		if err != nil {
			return false, err
		}
		for _, resource := range f.Resources {
			if resource.State == capacity.Unread {
				return false, resource.Err
			}
		}
		if !capacity.NameIsFree(f) {
			return false, nil
		}
	}
	return true, nil
}
