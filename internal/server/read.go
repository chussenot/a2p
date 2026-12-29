package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/upstream"
)

// target is a Capacity with its latest request, and its file on main once that was read.
type target struct {
	kind   *capacity.Kind
	name   string
	uid    string
	way    capacity.Way
	agent  string // the id of the owner, empty when there is no request
	action string // of the latest request, empty when there is none
	state  capacity.ChangeState
	merged string // the commit on main of the latest merged one, if any
	onMain bool
	owner  string // what the file says, for the annotations of the resources: the registry has the owner
	// From the file, or from the latest request when there is none. Nil when a2p does not
	// understand the file.
	parameters capacity.Parameters
	settings   *capacity.Settings
	// From the facts: the last commit of the file, and the execution that was the evidence.
	accepted   string
	run        *runplane.Run
	made       string
	evidenceAt time.Time
}

func targetOf(k *capacity.Kind, name string, latest *store.Request) *target {
	t := &target{kind: k, name: name}
	if latest == nil {
		return t
	}
	t.uid, t.way, t.settings = latest.CapacityUID, latest.Way, latest.Settings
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

// order is what a module is asked about.
func (s *Server) order(t *target) runplane.Order {
	o := s.modules.Order(t.kind, t.name, t.way)
	o.UID, o.Owner, o.Parameters, o.Settings = t.uid, t.owner, t.parameters, t.settings
	return o
}

// left says what a release leaves behind.
func (s *Server) left(t *target) string {
	return t.kind.Left(s.modules.Order(t.kind, t.name, t.way).Placement.Provider, t.settings)
}

// errUnreadable is the answer about a Capacity that a newer server made, or one with a newer configuration, in
// a way that this one does not have: another server can answer, or this one once it is replaced.
var errUnreadable = fmt.Errorf("the module, the format or the placement of the Capacity is of a newer a2p: %w", upstream.ErrUnavailable)

// readFile comes after the latest request was read: a merge between the two is then seen as an
// open change of a file on main, never as a release. A file with the id of another agent, or of another
// Capacity, is not that of the Capacity: nobody may see, change or remove it as their own.
func (s *Server) readFile(ctx context.Context, log *slog.Logger, t *target) error {
	if !s.modules.Reads(t.way) {
		return errUnreadable
	}
	module := s.modules.Named(t.way.Module)
	at := s.modules.Order(t.kind, t.name, t.way)
	path := module.File(at)
	content, ok, err := s.gitlab.File(ctx, path)
	if err != nil {
		return err
	}
	if t.onMain = ok; ok {
		asked, settled := t.parameters, t.settings
		found, err := module.Parse(at, content)
		if t.owner, t.parameters, t.settings = found.Owner, found.Parameters, found.Settings; err != nil {
			log.Warn("a file on main is not one of a Capacity", "path", path, "error", err.Error())
		}
		if t.agent != "" && (capacity.IsAgentID(t.owner) && t.owner != t.agent || found.UID != "" && found.UID != t.uid) {
			log.Warn("a file on main is of another agent or another Capacity than its Capacity", "path", path, "owner", t.owner, "uid", found.UID)
			t.parameters, t.settings = nil, nil
			if t.action == capacity.Create && t.state == capacity.Open {
				t.onMain, t.parameters, t.settings = false, asked, settled
			}
		}
	}
	return nil
}

// facts asks the module of the Capacity what became of the Capacity.
func (s *Server) facts(ctx context.Context, log *slog.Logger, t *target) (capacity.Facts, error) {
	f := capacity.Facts{OnMain: t.onMain, Action: t.action, State: t.state}
	f.ExecutionSource, f.AvailableSource, _ = s.modules.Sources(t.way)
	var err error
	if t.accepted, err = s.acceptedRevision(ctx, t); err != nil {
		return f, err
	}
	order := s.order(t)
	e, err := s.modules.Named(t.way.Module).Observe(ctx, runplane.Look{Order: order, OnMain: t.onMain, Accepted: t.accepted, Cluster: s.kube[order.Placement.Cluster], Log: log})
	if err != nil {
		return f, err
	}
	t.run, f.Execution, f.ExecutionMessage, f.Resources = e.Run, e.Execution, e.Message, e.Resources
	t.evidenceAt, f.EvidenceAt, t.made = e.At, e.At, e.Made
	f.EvidenceOld = !e.At.IsZero() && time.Since(e.At) > s.modules.Placements[t.way.Placement].MaxAge()
	return f, nil
}

// acceptedRevision is the last commit of main that touched the file, or "" if there never was
// one. git does not list a commit that a merge made invisible, so that of the latest request
// counts too.
func (s *Server) acceptedRevision(ctx context.Context, t *target) (string, error) {
	listed, err := s.gitlab.LastCommit(ctx, s.modules.Named(t.way.Module).File(s.order(t)))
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

// describeChange is the latest request that has a merge request, or nil.
func describeChange(o *store.Observed) map[string]any {
	r := o.LatestSubmitted()
	if r == nil {
		return nil
	}
	state := targetOf(nil, "", r).state
	d := map[string]any{
		"number": r.MergeRequest, "action": r.Action, "state": state, "url": r.MergeRequestURL, "submitted_at": timestamp(*r.SubmittedAt), "plan": "none",
	}
	if state == capacity.Merged && r.DecidedAt != nil {
		d["merged_at"] = timestamp(*r.DecidedAt)
	}
	if state == capacity.Open {
		d["mergeability"] = "checking"
	}
	if o.Seen != nil && o.Seen.Request == r.ID {
		d["plan"] = o.Seen.Plan
		if state == capacity.Open {
			d["mergeability"] = o.Seen.Mergeability
		}
	}
	return d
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
		parameters, offered := s.modules.Parameters(k, r.agent.Policy)
		if !offered || !k.In(r.call.version) {
			continue
		}
		kinds = append(kinds, kindIn(r.call.version, k, s.modules.Describe(k.Name).Engine, parameters, s.modules.OfferedPlans(k, r.agent.Policy), s.modules.Clouds(k, r.agent.Policy)))
	}
	return answer{status: http.StatusOK, body: map[string]any{"kinds": kinds}}, nil
}

// connectionOf is what a Capacity is used with, or nil, as a version of the capability says it.
func connectionOf(version string, modules spoken, k *capacity.Kind, o *store.Observed, p capacity.Parameters) any {
	return connectionIn(version, modules.Connection(o.Way, runplane.Order{Kind: k, Name: o.Name, UID: o.UID, Owner: o.AgentID, Parameters: p, Settings: o.Latest().Settings}))
}

// lastSeen is what was observed of the file on main, or what the latest request says of it when
// nothing was observed yet. Without parameters it is not a file of the Capacity.
func lastSeen(o *store.Observed) (onMain bool, p capacity.Parameters) {
	if o.Seen != nil {
		return o.Seen.OnMain, o.Seen.Parameters
	}
	r := o.Latest()
	merged := targetOf(nil, "", r).state == capacity.Merged
	return r.Action == capacity.Create && merged || r.Action == capacity.Change || r.Action == capacity.Release && !merged, r.OnMain()
}

func (s *Server) list(ctx context.Context, r request) (answer, error) {
	living, err := store.LivingCapacities(ctx, s.database, r.agent.ID)
	if err != nil {
		return answer{}, databaseError(err)
	}
	capacities := []any{}
	for i := range living {
		o := &living[i]
		if r.kind(o.Kind) == nil {
			continue
		}
		onMain, parameters := lastSeen(o)
		// A creation that was merged waits to be executed, before the file was seen.
		if onMain && parameters != nil || !onMain && (o.Phase == capacity.Requested || o.Phase == capacity.Provisioning || o.Seen == nil && targetOf(nil, "", o.Latest()).state == capacity.Open) {
			capacities = append(capacities, map[string]any{"id": capacity.ID(o.Kind, o.Name), "kind": o.Kind, "name": o.Name, "on_main": onMain, "parameters": parameters})
		}
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacities": capacities}}, nil
}

// phaseOf is the phase and the reason that are said of a Capacity, to its owner and in the
// catalog: unknown once what was seen is older than three minutes.
func phaseOf(o *store.Observed) (phase, reason string) {
	if o.Stale() {
		return capacity.Unknown, "observation_stale"
	}
	return o.Phase, o.Reason
}

var errNotFound = refuse("not_found", "You have no such Capacity.")

// inspect answers with what was last seen, and says when that was.
func (s *Server) inspect(ctx context.Context, r request) (answer, error) {
	k, name := r.parseID(r.PathValue("id"))
	if k == nil {
		return answer{}, errNotFound
	}
	o, err := store.OwnCapacity(ctx, s.database, r.agent.ID, k.Name, name)
	if err != nil {
		return answer{}, databaseError(err)
	}
	if o == nil {
		return answer{}, errNotFound
	}
	onMain, parameters := lastSeen(o)
	if onMain && parameters == nil {
		return answer{}, errNotFound
	}
	phase, reason := phaseOf(o)
	conditions, resources := []capacity.Condition{}, []capacity.Resource{}
	if o.Seen != nil {
		conditions, resources = o.Seen.Conditions, o.Seen.Resources
		if len(o.Seen.Projected) > 0 && !o.Stale() { // a stale answer says what was seen
			conditions = o.Seen.Projected
		}
	} else {
		applied, available, _ := s.modules.Sources(o.Way)
		for i, source := range []string{"gitlab", applied, available} {
			conditions = append(conditions, capacity.Condition{
				Type: []string{"Accepted", "Applied", "Available"}[i], Status: "Unknown", Reason: store.NotObserved, Message: "Nobody has looked yet.", Source: source,
			})
		}
	}
	if o.Stale() {
		for i, c := range conditions {
			conditions[i].Status, conditions[i].Reason = "Unknown", reason
			conditions[i].Message = fmt.Sprintf("Not observed since %s. It was %s then, with the reason %s: %s", timestamp(o.ObservedAt), c.Status, reasonIn(r.call.version, c.Reason), c.Message)
		}
	}
	body := map[string]any{
		"id": capacity.ID(k.Name, name), "kind": k.Name, "name": name, "owner": r.agent.Name,
		"phase": phase, "reason": reasonIn(r.call.version, reason), "conditions": conditionsIn(r.call.version, conditions),
		"parameters": parameters, "observed_at": timestamp(o.TrueAt()),
	}
	if !neutral(r.call.version) {
		body["provisioner"], body["resources"] = s.modules.Engine(o.Module), resources
	}
	if change := describeChange(o); change != nil {
		body["change"] = change
	}
	if connection := connectionOf(r.call.version, s.modules, k, o, parameters); connection != nil { // whatever the phase
		body["connection"] = connection
	}
	return answer{status: http.StatusOK, body: map[string]any{"capacity": body}}, nil
}
