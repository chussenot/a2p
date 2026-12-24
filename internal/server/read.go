package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
)

// change is a merge request of the server with its record.
type change struct {
	gitlab.MergeRequest
	record capacity.Record
}

func (c change) state() capacity.ChangeState {
	switch c.State {
	case "merged":
		return capacity.Merged
	case "closed":
		return capacity.Closed
	}
	return capacity.Open // also locked, which is a merge under way
}

// changes returns the server's changes whose record satisfies keep, the newest first.
func (s *Server) changes(ctx context.Context, state, search string, keep func(capacity.Record) bool) ([]change, error) {
	requests, err := s.gitlab.MergeRequests(ctx, state, search)
	if err != nil {
		return nil, err
	}
	var cs []change
	for _, m := range requests {
		if r, ok := capacity.ParseDescription(m.Description); ok && keep(r) {
			cs = append(cs, change{m, r})
		}
	}
	slices.SortFunc(cs, func(a, b change) int { return b.Number - a.Number })
	return cs, nil
}

// target is a Capacity as GitLab knows it.
type target struct {
	kind    *capacity.Kind
	name    string
	changes []change // the newest first
	onMain  bool
	// From the file, or from the latest change when there is none. The owner is empty when
	// nobody has it: no change, or a file that a2p does not understand.
	owner      string
	parameters capacity.Parameters
}

func (t *target) id() string { return capacity.ID(t.kind.Name, t.name) }

func (t *target) latest() *change {
	if len(t.changes) == 0 {
		return nil
	}
	return &t.changes[0]
}

// find reads the changes of a Capacity, then its file. In this order a merge between the two
// is seen as an open change of a file on main, never as a release.
func (s *Server) find(ctx context.Context, r request, k *capacity.Kind, name string) (*target, error) {
	t := &target{kind: k, name: name}
	var err error
	if t.changes, err = s.changesOf(ctx, t.id()); err != nil {
		return nil, err
	}
	return t, s.readFile(ctx, r, t)
}

func (s *Server) changesOf(ctx context.Context, id string) ([]change, error) {
	return s.changes(ctx, "all", id, func(r capacity.Record) bool { return r.Capacity == id })
}

func (s *Server) readFile(ctx context.Context, r request, t *target) error {
	content, ok, err := s.gitlab.File(ctx, t.kind.Path(t.name))
	if err != nil {
		return err
	}
	if t.onMain = ok; ok {
		if t.owner, t.parameters, err = t.kind.Parse(t.name, content); err != nil {
			r.log.Warn("a file on main is not one of a Capacity", "path", t.kind.Path(t.name), "error", err.Error())
		}
		return nil
	}
	if latest := t.latest(); latest != nil {
		t.owner = latest.record.Agent
	}
	for _, c := range t.changes {
		if c.record.Parameters != nil {
			t.parameters = c.record.Parameters
			break
		}
	}
	return nil
}

// facts reads the execution, then the resources: an execution that ends in between is not
// taken for a drift.
func (s *Server) facts(ctx context.Context, r request, t *target) (capacity.Facts, error) {
	o := observers[t.kind.Name]
	f := capacity.Facts{OnMain: t.onMain, ExecutionSource: o.executes, AvailableSource: o.provides}
	if latest := t.latest(); latest != nil {
		f.Action, f.State = latest.record.Action, latest.state()
	}
	accepted, err := s.acceptedRevision(ctx, t)
	if err != nil {
		return f, err
	}
	if accepted != "" {
		if f.Execution, f.ExecutionMessage, err = o.execution(ctx, s, r, t, accepted); err != nil {
			return f, err
		}
	}
	f.Resources = o.resources(ctx, s, r, t)
	return f, nil
}

// acceptedRevision is the last commit of main that touched the file, or "" if there never was
// one. git does not list a commit that a merge made invisible, so the latest merged change
// counts too.
func (s *Server) acceptedRevision(ctx context.Context, t *target) (string, error) {
	listed, err := s.gitlab.LastCommit(ctx, t.kind.Path(t.name))
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(t.changes, func(c change) bool { return c.state() == capacity.Merged })
	if i < 0 {
		return listed, nil
	}
	merged := t.changes[i].MergedSHA()
	if listed == "" {
		return merged, nil
	}
	contains, err := s.gitlab.Contains(ctx, listed, merged)
	switch {
	case errors.Is(err, gitlab.ErrUnknownCommit):
		return listed, nil
	case err != nil || contains:
		return listed, err
	}
	return merged, nil
}

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// changeURL is GitLab's path under the address agents can reach: GitLab knows itself by a
// name that resolves only in the cluster.
func (s *Server) changeURL(m gitlab.MergeRequest) string {
	u, err := url.Parse(m.WebURL)
	if err != nil {
		return s.config.GitLab.URL
	}
	return s.config.GitLab.URL + u.EscapedPath()
}

func (s *Server) describeChange(ctx context.Context, c *change) (map[string]any, error) {
	state := c.state()
	d := map[string]any{
		"number": c.Number, "action": c.record.Action, "state": state,
		"url": s.changeURL(c.MergeRequest), "submitted_at": timestamp(c.CreatedAt),
	}
	if state == capacity.Merged && !c.MergedAt.IsZero() {
		d["merged_at"] = timestamp(c.MergedAt)
	}
	full, err := s.gitlab.MergeRequest(ctx, c.Number)
	if err != nil {
		return nil, err
	}
	d["plan"] = "none"
	if full.HeadPipeline != nil {
		switch full.HeadPipeline.Status {
		case "skipped":
		case "success":
			d["plan"] = "passed"
		case "failed", "canceled":
			d["plan"] = "failed"
		default:
			d["plan"] = "running"
		}
	}
	if state == capacity.Open {
		switch full.MergeStatus {
		case "mergeable", "conflict":
			d["mergeability"] = full.MergeStatus
		case "need_rebase":
			d["mergeability"] = "needs_rebase"
		case "checking", "unchecked", "preparing", "approvals_syncing":
			d["mergeability"] = "checking"
		default:
			d["mergeability"] = "blocked"
		}
	}
	return d, nil
}

func (s *Server) listKinds(_ context.Context, r request) (answer, error) {
	kinds := []any{}
	for _, k := range capacity.Kinds() {
		policy, ok := r.agent.Kinds[k.Name]
		if !ok {
			continue
		}
		parameters := slices.Clone(k.Parameters)
		for i, p := range parameters {
			if limit, ok := policy.Max[p.Name]; ok {
				parameters[i].Maximum = min(p.Maximum, limit)
			}
		}
		kinds = append(kinds, map[string]any{
			"kind": k.Name, "description": k.Description, "provisioner": k.Provisioner, "parameters": parameters,
		})
	}
	return answer{status: http.StatusOK, body: map[string]any{"kinds": kinds}}, nil
}

// list reads each file of main. shortcut: one call per file, one after the other; read an
// archive of the directory when there are hundreds.
func (s *Server) list(ctx context.Context, r request) (answer, error) {
	open, err := s.openChanges(ctx, r.agent)
	if err != nil {
		return answer{}, err
	}
	found := map[string]any{}
	add := func(t *target) {
		found[t.id()] = map[string]any{
			"id": t.id(), "kind": t.kind.Name, "name": t.name, "on_main": t.onMain, "parameters": t.parameters,
		}
	}
	for _, c := range open {
		if c.record.Action == capacity.Create {
			add(&target{kind: capacity.Lookup(c.record.Kind), name: c.record.Name, parameters: c.record.Parameters})
		}
	}
	for _, k := range capacity.Kinds() {
		files, err := s.gitlab.Files(ctx, k.Directory())
		if err != nil {
			return answer{}, err
		}
		for _, file := range files {
			name, ok := strings.CutSuffix(file, ".json")
			if !ok || !capacity.ValidName(name) {
				continue
			}
			t := &target{kind: k, name: name}
			if err := s.readFile(ctx, r, t); err != nil {
				return answer{}, err
			}
			if t.onMain && t.owner == r.agent.Name {
				add(t)
			}
		}
	}
	capacities := []any{}
	for _, id := range sortedKeys(found) {
		capacities = append(capacities, found[id])
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacities": capacities}}, nil
}

func (s *Server) openChanges(ctx context.Context, a *Agent) ([]change, error) {
	return s.changes(ctx, "opened", "", func(r capacity.Record) bool { return r.Agent == a.Name })
}

var errNotFound = refuse("not_found", "You have no such Capacity.")

func (s *Server) inspect(ctx context.Context, r request) (answer, error) {
	k, name := capacity.ParseID(r.PathValue("id"))
	if k == nil {
		return answer{}, errNotFound
	}
	t, err := s.find(ctx, r, k, name)
	if err != nil {
		return answer{}, err
	}
	if t.owner != r.agent.Name {
		return answer{}, errNotFound
	}
	latest := t.latest()
	var f capacity.Facts
	if !t.onMain && latest.record.Action == capacity.Create && latest.state() != capacity.Merged {
		// Nothing was accepted, so there is nothing to look for.
		o := observers[k.Name]
		f = capacity.Facts{Action: capacity.Create, State: latest.state(), ExecutionSource: o.executes, AvailableSource: o.provides}
	} else if f, err = s.facts(ctx, r, t); err != nil {
		return answer{}, err
	}
	status, _ := capacity.Decide(f)
	if status.Phase == capacity.Released && k.Remains != "" {
		status.Conditions[2].Message += " " + k.Remains
	}
	resources := f.Resources
	if resources == nil {
		resources = []capacity.Resource{}
	}
	body := map[string]any{
		"id": t.id(), "kind": k.Name, "name": name, "owner": t.owner, "provisioner": k.Provisioner,
		"phase": status.Phase, "reason": status.Reason, "conditions": status.Conditions,
		"parameters": t.parameters, "resources": resources, "observed_at": timestamp(time.Now()),
	}
	if latest != nil {
		if body["change"], err = s.describeChange(ctx, latest); err != nil {
			return answer{}, err
		}
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacity": body}}, nil
}
