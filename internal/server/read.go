package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/store"
)

// target is a Capacity with its latest request, and its file on main once that was read.
type target struct {
	kind   *capacity.Kind
	name   string
	agent  string // the id of the owner, empty when there is no request
	action string // of the latest request, empty when there is none
	state  capacity.ChangeState
	merged string // the commit on main of the latest merged one, if any
	onMain bool
	owner  string // what the file says, for the annotations of the resources: the registry has the owner
	// From the file, or from the latest request when there is none. Nil when a2p does not
	// understand the file.
	parameters capacity.Parameters
	// From the facts: the last commit of the file, and the pipeline whose job was the evidence.
	accepted string
	pipeline *gitlab.Pipeline
}

func targetOf(k *capacity.Kind, name string, latest *store.Request) *target {
	t := &target{kind: k, name: name}
	if latest == nil {
		return t
	}
	t.agent, t.action, t.merged, t.parameters = latest.AgentID, latest.Action, latest.MergedSHA, latest.Parameters
	if t.action == capacity.Release {
		t.parameters = latest.PreviousParameters
	}
	switch latest.Status {
	case store.Queued, store.Submitted:
		t.state = capacity.Open
	case store.Rejected, store.NotSubmitted:
		t.state = capacity.Closed
	default:
		t.state = capacity.Merged
	}
	return t
}

// readFile comes after the latest request was read: a merge between the two is then seen as an
// open change of a file on main, never as a release. A file with the id of another agent is not that
// of the Capacity: nobody may see, change or remove it as their own.
func (s *Server) readFile(ctx context.Context, log *slog.Logger, t *target) error {
	content, ok, err := s.gitlab.File(ctx, t.kind.Path(t.name))
	if err != nil {
		return err
	}
	if t.onMain = ok; ok {
		asked := t.parameters
		if t.owner, t.parameters, err = t.kind.Parse(t.name, content); err != nil {
			log.Warn("a file on main is not one of a Capacity", "path", t.kind.Path(t.name), "error", err.Error())
		}
		if t.agent != "" && capacity.IsAgentID(t.owner) && t.owner != t.agent {
			log.Warn("a file on main is of another agent than its Capacity", "path", t.kind.Path(t.name), "owner", t.owner)
			t.parameters = nil
			if t.action == capacity.Create && t.state == capacity.Open {
				t.onMain, t.parameters = false, asked
			}
		}
	}
	return nil
}

// facts reads the execution, then the resources: an execution that ends in between is not
// taken for a drift.
func (s *Server) facts(ctx context.Context, log *slog.Logger, t *target) (capacity.Facts, error) {
	o := observers[t.kind.Name]
	f := capacity.Facts{OnMain: t.onMain, Action: t.action, State: t.state, ExecutionSource: t.kind.Executes, AvailableSource: t.kind.Provides}
	var err error
	t.accepted, err = s.acceptedRevision(ctx, t)
	if err != nil {
		return f, err
	}
	if t.accepted != "" {
		if f.Execution, f.ExecutionMessage, err = o.execution(ctx, s, log, t, t.accepted); err != nil {
			return f, err
		}
	}
	f.Resources = o.resources(ctx, s, log, t)
	return f, nil
}

// acceptedRevision is the last commit of main that touched the file, or "" if there never was
// one. git does not list a commit that a merge made invisible, so that of the latest request
// counts too.
func (s *Server) acceptedRevision(ctx context.Context, t *target) (string, error) {
	listed, err := s.gitlab.LastCommit(ctx, t.kind.Path(t.name))
	if err != nil || t.merged == "" {
		return listed, err
	}
	if listed == "" {
		return t.merged, nil
	}
	contains, err := s.gitlab.Contains(ctx, listed, t.merged)
	switch {
	case errors.Is(err, gitlab.ErrUnknownCommit):
		return listed, nil
	case err != nil || contains:
		return listed, err
	}
	return t.merged, nil
}

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// reachable is GitLab's path under the address agents can reach: GitLab knows itself by a
// name that resolves only in the cluster.
func (s *Server) reachable(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return s.config.GitLab.URL
	}
	return s.config.GitLab.URL + u.EscapedPath()
}

func (s *Server) describeChange(ctx context.Context, action string, m *gitlab.MergeRequest) (map[string]any, error) {
	state := stateOf(m)
	d := map[string]any{
		"number": m.Number, "action": action, "state": state, "url": s.reachable(m.WebURL), "submitted_at": timestamp(m.CreatedAt),
	}
	if state == capacity.Merged && !m.MergedAt.IsZero() {
		d["merged_at"] = timestamp(m.MergedAt)
	}
	full, err := s.gitlab.MergeRequest(ctx, m.Number)
	if err != nil {
		return nil, err
	}
	d["plan"] = planOf(&full)
	if state == capacity.Open {
		d["mergeability"] = mergeabilityOf(&full)
	}
	return d, nil
}

func planOf(m *gitlab.MergeRequest) string {
	if m.HeadPipeline == nil {
		return "none"
	}
	switch m.HeadPipeline.Status {
	case "skipped":
		return "none"
	case "success":
		return "passed"
	case "failed", "canceled":
		return "failed"
	}
	return "running"
}

func mergeabilityOf(m *gitlab.MergeRequest) string {
	switch m.MergeStatus {
	case "mergeable", "conflict":
		return m.MergeStatus
	case "need_rebase":
		return "needs_rebase"
	case "checking", "unchecked", "preparing", "approvals_syncing":
		return "checking"
	}
	return "blocked"
}

func (s *Server) listKinds(_ context.Context, r request) (answer, error) {
	kinds := []any{}
	for _, k := range capacity.Kinds() {
		policy, ok := r.agent.Policy.Kinds[k.Name]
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

// list reads the file of each Capacity. shortcut: one call per file, one after the other; read an
// archive of the directory when an agent has hundreds.
func (s *Server) list(ctx context.Context, r request) (answer, error) {
	living, err := store.LivingRequests(ctx, s.database, r.agent.ID)
	if err != nil {
		return answer{}, databaseError(err)
	}
	found := map[string]any{}
	for i := range living {
		k := capacity.Lookup(living[i].Kind)
		t := targetOf(k, living[i].Name, &living[i])
		if err := s.readFile(ctx, r.log, t); err != nil {
			return answer{}, err
		}
		if t.onMain && t.parameters != nil || !t.onMain && t.action == capacity.Create && t.state == capacity.Open {
			id := capacity.ID(k.Name, t.name)
			found[id] = map[string]any{"id": id, "kind": k.Name, "name": t.name, "on_main": t.onMain, "parameters": t.parameters}
		}
	}
	capacities := []any{}
	for _, id := range sortedKeys(found) {
		capacities = append(capacities, found[id])
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacities": capacities}}, nil
}

var errNotFound = refuse("not_found", "You have no such Capacity.")

func (s *Server) inspect(ctx context.Context, r request) (answer, error) {
	k, name := capacity.ParseID(r.PathValue("id"))
	if k == nil {
		return answer{}, errNotFound
	}
	own, err := store.OwnRequest(ctx, s.database, r.agent.ID, k.Name, name)
	if err != nil {
		return answer{}, databaseError(err)
	}
	// One that ended has given its name away, or was never accepted.
	if own == nil || own.EndedAt != nil && (own.Action != capacity.Create || own.Status != store.Rejected) {
		return answer{}, errNotFound
	}
	t := targetOf(k, name, own)
	var m *gitlab.MergeRequest
	if own.MergeRequest != 0 {
		if m, err = s.mergeRequestOf(ctx, own.Branch); err != nil {
			return answer{}, err
		}
	}
	if own.EndedAt == nil {
		if m != nil {
			t.state, t.merged = stateOf(m), "" // the owner can have decided since
			if t.state == capacity.Merged {
				t.merged = m.MergedSHA()
			}
		}
		if err := s.readFile(ctx, r.log, t); err != nil {
			return answer{}, err
		}
		if t.onMain && t.parameters == nil {
			return answer{}, errNotFound
		}
	}
	var f capacity.Facts
	if !t.onMain && t.action == capacity.Create && t.state != capacity.Merged {
		// Nothing was accepted, so there is nothing to look for.
		f = capacity.Facts{Action: t.action, State: t.state, ExecutionSource: k.Executes, AvailableSource: k.Provides}
	} else if f, err = s.facts(ctx, r.log, t); err != nil {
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
		"id": capacity.ID(k.Name, name), "kind": k.Name, "name": name, "owner": r.agent.Name, "provisioner": k.Provisioner,
		"phase": status.Phase, "reason": status.Reason, "conditions": status.Conditions,
		"parameters": t.parameters, "resources": resources, "observed_at": timestamp(time.Now()),
	}
	if m != nil {
		if body["change"], err = s.describeChange(ctx, own.Action, m); err != nil {
			return answer{}, err
		}
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacity": body}}, nil
}
