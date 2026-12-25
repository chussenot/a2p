package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
	"github.com/chussenot/a2p/internal/upstream"
)

var (
	keyPattern = regexp.MustCompile(`^[\x20-\x7e]{22,255}$`)

	errForbidden = &ucp.Error{Status: http.StatusForbidden, Code: "forbidden", Content: "Your policy does not allow this kind."}
	errKeyReused = &ucp.Error{Status: http.StatusConflict, Code: "idempotency_key_reused", Content: "This idempotency key was used for another request."}
	errOutcome   = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Content: "The request may have been submitted. Repeat it with the same idempotency key."}
	errForeign   = &ucp.Error{Status: http.StatusBadGateway, Code: "upstream_refused", Content: "GitLab did not accept the request, and the server cannot tell why."}
	errBusy      = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable", Content: "Another request takes too long. Try again."}

	// errStale means that GitLab changed between the checks and the commit.
	errStale = errors.New("GitLab refused the commit")
)

// write is a request to change something.
type write struct {
	request
	action      string
	kind        *capacity.Kind
	name        string
	raw         map[string]json.RawMessage
	parameters  capacity.Parameters
	digest      string
	fingerprint string
}

func (w *write) id() string { return capacity.ID(w.kind.Name, w.name) }

// audited logs who asked for what, and what became of it.
func (s *Server) audited(r request, action string, subject *string, f func() (*change, bool, error)) (answer, error) {
	c, replayed, err := f()
	id := shortened(*subject)
	if err != nil {
		r.log.Info("write", "action", action, "capacity", id, "outcome", codeOf(err))
		return answer{}, err
	}
	outcome := "submitted"
	if replayed {
		outcome = "replayed"
	}
	r.log.Info("write", "action", action, "capacity", id, "outcome", outcome, "merge_request", c.Number)
	return s.receipt(c), nil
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
func (s *Server) receipt(c *change) answer {
	message := "Submitted for review. Nothing is provisioned until the merge request is merged."
	switch c.record.Action {
	case capacity.Change:
		message = "Submitted for review. Nothing changes until the merge request is merged."
	case capacity.Release:
		message = "Submitted for review. Nothing is removed until the merge request is merged."
	}
	receipt := map[string]any{
		"id": c.record.Capacity, "action": c.record.Action, "message": message,
		"change": map[string]any{"number": c.Number, "url": s.changeURL(c.MergeRequest), "submitted_at": timestamp(c.CreatedAt)},
	}
	if c.record.Parameters != nil {
		receipt["parameters"] = c.record.Parameters
	}
	return answer{http.StatusAccepted, prefix + "/capacities/" + c.record.Capacity, map[string]any{"receipt": receipt}}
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
		digest: capacity.RequestDigest(r.agent.Name, key), fingerprint: capacity.Fingerprint(r.Method, r.URL.Path, body),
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
	return s.audited(r, capacity.Create, &id, func() (*change, bool, error) {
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
		if w.kind = capacity.Lookup(kind); w.kind == nil {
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
	return s.audited(r, action, &id, func() (*change, bool, error) {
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
		if capacity.Lookup(kind) == nil {
			return nil, false, errForbidden
		}
		if w.kind, w.name = capacity.ParseID(id); w.kind == nil {
			return nil, false, errNotFound
		}
		return s.submit(ctx, w)
	})
}

// submit turns a request into one merge request, or finds the one it already became.
func (s *Server) submit(ctx context.Context, w *write) (*change, bool, error) {
	select {
	case s.writing <- struct{}{}:
		defer func() { <-s.writing }()
	case <-ctx.Done():
		return nil, false, errBusy
	}
	c, replayed, err := s.attempt(ctx, w)
	if errors.Is(err, errStale) {
		if c, replayed, err = s.attempt(ctx, w); errors.Is(err, errStale) {
			err = errForeign
		}
	}
	return c, replayed, err
}

func (s *Server) attempt(ctx context.Context, w *write) (*change, bool, error) {
	t := &target{kind: w.kind, name: w.name}
	var err error
	if t.changes, err = s.changesOf(ctx, w.id()); err != nil {
		return nil, false, err
	}
	n := 1
	for _, c := range t.changes {
		n = max(n, capacity.BranchNumber(c.SourceBranch, w.kind.Name, w.name)+1)
	}
	finished, err := s.finish(ctx, w, n)
	if err != nil {
		return nil, false, err
	}
	if c, err := s.replay(ctx, w); c != nil || err != nil {
		return c, true, err
	}
	if finished { // its change is open now
		if t.changes, err = s.changesOf(ctx, w.id()); err != nil {
			return nil, false, err
		}
	}
	if err := s.readFile(ctx, w.request, t); err != nil {
		return nil, false, err
	}
	if err := s.check(ctx, w, t); err != nil {
		return nil, false, err
	}
	c, err := s.record(ctx, w, n)
	return c, false, err
}

// finish creates the merge request of a branch that has none, for a request that was cut off.
func (s *Server) finish(ctx context.Context, w *write, n int) (bool, error) {
	branch := capacity.Branch(w.kind.Name, w.name, n)
	difference, ok, err := s.gitlab.Difference(ctx, branch)
	if err != nil || !ok {
		return false, err
	}
	record, ok, err := s.recorded(ctx, w, branch, difference)
	if err != nil {
		return false, err
	}
	if !ok {
		w.log.Error("a branch of a2p has something else than a request", "branch", branch)
		return false, errForeign
	}
	m, err := s.gitlab.CreateMergeRequest(ctx, branch, record.Title(), record.Description())
	switch {
	case errors.Is(err, upstream.ErrConflict): // another server was faster
	case err != nil:
		w.log.Warn("upstream", "error", err.Error())
		return false, errOutcome
	default:
		// The agent of the record, who may not be the one of this request.
		w.call.log.Info("write", "agent", record.Agent, "action", record.Action, "capacity", record.Capacity,
			"outcome", "completed", "merge_request", m.Number)
	}
	return true, nil
}

// recorded returns the record of a branch that has exactly the commit it describes. The
// server gives its name to the merge request, so a message is not enough.
func (s *Server) recorded(ctx context.Context, w *write, branch string, d gitlab.Difference) (capacity.Record, bool, error) {
	if len(d.Commits) != 1 || len(d.Files) != 1 {
		return capacity.Record{}, false, nil
	}
	record, ok := capacity.ParseCommitMessage(d.Commits[0].Message)
	file, path := d.Files[0], w.kind.Path(w.name)
	if !ok || record.Capacity != w.id() || file.NewPath != path || file.OldPath != path ||
		file.New != (record.Action == capacity.Create) || file.Deleted != (record.Action == capacity.Release) {
		return record, false, nil
	}
	if file.Deleted {
		return record, true, nil
	}
	want, err := w.kind.Render(w.name, record.Agent, record.Parameters)
	if err != nil {
		return record, false, err
	}
	content, ok, err := s.gitlab.FileOf(ctx, branch, path)
	return record, ok && bytes.Equal(content, want), err
}

// replay finds the change this request already became. A request in progress elsewhere can
// have the same digest: the one that asked for the same is the answer.
func (s *Server) replay(ctx context.Context, w *write) (*change, error) {
	same, err := s.changes(ctx, "all", w.digest, func(r capacity.Record) bool {
		return r.Request == w.digest && r.Agent == w.agent.Name
	})
	if err != nil || len(same) == 0 {
		return nil, err
	}
	for i := len(same) - 1; i >= 0; i-- { // the lowest number first
		if same[i].record.Fingerprint == w.fingerprint {
			return &same[i], nil
		}
	}
	return nil, errKeyReused
}

// check says whether the request can be submitted, in the order of the design.
func (s *Server) check(ctx context.Context, w *write, t *target) error {
	if w.action != capacity.Create {
		if err := owns(w.agent, t); err != nil {
			return err
		}
	}
	if w.action != capacity.Release {
		if err := w.checkPolicy(); err != nil {
			return err
		}
	}
	latest := t.latest()
	open := latest != nil && latest.state() == capacity.Open
	switch w.action {
	case capacity.Create:
		if open && latest.record.Action == capacity.Create && t.owner == w.agent.Name && !t.onMain {
			return s.inProgress(latest)
		}
		if err := s.checkName(ctx, w, t); err != nil {
			return err
		}
	case capacity.Change:
		if maps.Equal(w.parameters, t.parameters) {
			return refuse("no_change", "The parameters are already those of the Capacity.")
		}
	}
	if open {
		return s.inProgress(latest)
	}
	mine, err := s.openChanges(ctx, w.agent)
	if err != nil {
		return err
	}
	if limit := w.agent.Policy.MaxOpenChanges; len(mine) >= limit {
		return refuse("too_many_changes", "You have %d open changes, and may have %d.", len(mine), limit)
	}
	return nil
}

func (s *Server) inProgress(c *change) error {
	return refuse("change_in_progress", "The merge request %d of this Capacity is open: %s", c.Number, s.changeURL(c.MergeRequest))
}

// owns says whether the agent can change or release the Capacity.
func owns(a *store.Agent, t *target) error {
	switch latest := t.latest(); {
	case t.owner != a.Name:
		return errNotFound
	case t.onMain:
		return nil
	case latest.record.Action == capacity.Create && latest.state() == capacity.Open:
		return refuse("change_in_progress", "The creation of this Capacity is not merged yet: merge request %d.", latest.Number)
	case latest.record.Action == capacity.Create && latest.state() == capacity.Closed:
		return errNotFound
	}
	return refuse("already_released", "This Capacity is released or being released.")
}

func (w *write) checkPolicy() error {
	policy, ok := w.agent.Policy.Kinds[w.kind.Name]
	if !ok {
		return errForbidden
	}
	parameters, problems := w.kind.Check(w.raw)
	if len(problems) > 0 {
		return invalid(problems...)
	}
	w.parameters = parameters
	if problems := w.kind.OverLimit(parameters, policy.Max); len(problems) > 0 {
		return refuseAll("limit_exceeded", problems)
	}
	return nil
}

// checkName keeps a name from passing to an agent with what is left under it.
func (s *Server) checkName(ctx context.Context, w *write, t *target) error {
	taken := refuse("name_unavailable", "The name %s is in use, or not yet free again.", w.name)
	if latest := t.latest(); t.onMain || latest != nil && latest.state() == capacity.Open {
		return taken
	}
	f, err := s.facts(ctx, w.request, t)
	if err != nil {
		return err
	}
	for _, resource := range f.Resources {
		if resource.State == capacity.Unread {
			return resource.Err
		}
	}
	if !capacity.NameIsFree(f) {
		return taken
	}
	return nil
}

// record makes the two writes: the commit on a new branch, then its merge request.
func (s *Server) record(ctx context.Context, w *write, n int) (*change, error) {
	r := capacity.Record{
		Capacity: w.id(), Kind: w.kind.Name, Name: w.name, Action: w.action, Agent: w.agent.Name,
		Parameters: w.parameters, Request: w.digest, Fingerprint: w.fingerprint,
	}
	commit := gitlab.Commit{
		Branch: capacity.Branch(r.Kind, r.Name, n), Message: r.CommitMessage(),
		AuthorName: r.Agent, AuthorEmail: r.Agent + "@a2p.invalid",
		Action: map[string]string{capacity.Create: "create", capacity.Change: "update", capacity.Release: "delete"}[r.Action],
		Path:   w.kind.Path(w.name),
	}
	if r.Action != capacity.Release {
		content, err := w.kind.Render(w.name, w.agent.Name, w.parameters)
		if err != nil {
			return nil, err
		}
		commit.Content = string(content)
	}
	if err := s.gitlab.CreateCommit(ctx, commit); err != nil {
		w.log.Warn("upstream", "error", err.Error())
		switch {
		case errors.Is(err, upstream.ErrInvalid):
			return nil, errStale
		case errors.Is(err, upstream.ErrUnavailable):
			return nil, errOutcome
		}
		return nil, err
	}
	m, err := s.gitlab.CreateMergeRequest(ctx, commit.Branch, r.Title(), r.Description())
	if err == nil {
		return &change{m, r}, nil
	}
	w.log.Warn("upstream", "error", err.Error())
	if errors.Is(err, upstream.ErrConflict) {
		// Another server found the branch first and finished the request.
		if c, _ := s.replay(ctx, w); c != nil {
			return c, nil
		}
	}
	return nil, errOutcome
}
