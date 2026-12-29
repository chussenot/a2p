package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/upstream"
)

const (
	// shortcut: 4 at once for each cluster, each of 5 to 7 calls, keep up with several hundred Capacities that are
	// observed once a minute; skip GitLab while the head of main is the same when there are more.
	observing    = 4
	observeEvery = time.Second // when none is due
)

// observeDue observes the Capacities of one cluster that are due, whether an agent asks or not, until ctx is done.
// Waiting for a cluster that is slow or silent, it keeps nobody from what is in the others.
func (s *Server) observeDue(ctx context.Context, cluster string) {
	said := ""
	for ctx.Err() == nil {
		found, err := s.observeNext(ctx, cluster)
		message, pause := "", observeEvery
		if err != nil {
			message, pause = err.Error(), deliverEvery
		}
		if message != said && message != "" { // once, however long it lasts
			s.log.Warn("observer", "error", message)
		}
		said = message
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// observeNext observes the Capacity of a cluster that is due first, and says whether there was one. The error is
// the database's. A stop of the server does not cut it off.
func (s *Server) observeNext(ctx context.Context, cluster string) (found bool, err error) {
	defer func() {
		if p := recover(); p != nil { // the others still have to be observed
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	// From before the lease, so that the work ends before the lease does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.requestLimit)
	defer cancel()
	o, err := store.LeaseObservation(ctx, s.database, s.modules.Ways().In(cluster))
	if o == nil || err != nil {
		return o != nil, databaseError(err)
	}
	log := s.log.With("agent", o.AgentName, "capacity", capacity.ID(o.Kind, o.Name))
	sight, failure := s.look(ctx, log, o)
	ctx, cancel = s.lasting(ctx)
	defer cancel()
	if failure == nil {
		if err = store.RecordObservation(ctx, s.database, o, sight); errors.Is(err, store.ErrLeaseLost) {
			return true, nil // a later one knows better
		}
		return true, databaseError(err)
	}
	class := "upstream_refused"
	if errors.Is(failure, upstream.ErrUnavailable) {
		class = "upstream_unavailable"
	}
	if class != o.Error {
		log.Warn("observation", "error", failure.Error())
	}
	return true, databaseError(store.RetryObservation(ctx, s.database, o, class))
}

// look reads what became of a Capacity: after its requests, which the lease has read, its file, the
// execution and the resources, and at last the merge request. A merge in between is then seen as an
// open request of what is on main already, never as a release.
func (s *Server) look(ctx context.Context, log *slog.Logger, o *store.Observed) (*store.Sight, error) {
	k := capacity.Lookup(o.Kind)
	if k == nil {
		return nil, errUnknownKind(o.Kind)
	}
	sight := &store.Sight{Observation: store.Observation{Conditions: []capacity.Condition{}, Resources: []capacity.Resource{}}}
	latest := o.Latest()
	if latest == nil {
		return sight, nil
	}
	t := targetOf(k, o.Name, latest)
	merged := o.LatestMerged()
	if merged != nil {
		t.merged = merged.MergedSHA
	}
	f := capacity.Facts{Action: t.action, State: t.state}
	f.ExecutionSource, f.AvailableSource, _ = s.modules.Sources(o.Way)
	if o.EndedAt != nil {
		// Its name, its file and its resources can be another's by now. Whoever took the name found it free,
		// or the last word was said already.
		f.Execution, f.ExecutionMessage = capacity.Executed, "The Capacity had ended before it was observed."
	} else {
		if err := s.readFile(ctx, log, t); err != nil {
			return nil, err
		}
		if t.onMain || t.action != capacity.Create || t.state == capacity.Merged { // else there is nothing to look for
			var err error
			if f, err = s.facts(ctx, log, t); err != nil {
				return nil, err
			}
		}
	}
	status, _ := capacity.Decide(f)
	if left := s.left(t); status.Phase == capacity.Released && left != "" {
		status.Conditions[2].Message += " " + left
	}
	for i := range status.Conditions { // PostgreSQL has no place for a NUL, which a provider's message could have
		status.Conditions[i].Message = strings.ReplaceAll(status.Conditions[i].Message, "\x00", "")
	}
	sight.Phase, sight.Reason, sight.Conditions = status.Phase, status.Reason, status.Conditions
	sight.OnMain, sight.Parameters, sight.EvidenceAt = t.onMain, t.parameters, known(t.evidenceAt)
	sight.Resources = append(sight.Resources, f.Resources...)
	if t.run != nil {
		sight.Run = store.Run{RunID: t.run.ID, RunRevision: t.run.Revision, RunBeganAt: known(t.run.Began), RunEndedAt: known(t.run.Ended)}
		if t.run.URL != "" {
			sight.RunURL = s.reachable(t.run.URL)
		}
		if f.ExecutionSource == "gitlab" { // what GitLab executes is a pipeline
			sight.PipelineID, _ = strconv.Atoi(t.run.ID)
		}
	}

	answered := t.onMain || t.accepted != ""
	if submitted := o.LatestSubmitted(); submitted != nil {
		m, err := s.gitlab.MergeRequest(ctx, submitted.MergeRequest)
		if err != nil && !errors.Is(err, upstream.ErrNotFound) {
			return nil, err
		}
		answered = answered || err == nil
		sight.Request, sight.Plan, sight.Mergeability = submitted.ID, "none", "checking"
		if err == nil && m.Merges(submitted.Branch) { // else GitLab was built again
			sight.Plan, sight.Mergeability = planOf(&m), mergeabilityOf(&m)
			// It can have been merged since the follower looked, or be on main and not said to be merged yet.
			sight.Unrecorded = targetOf(nil, "", submitted).state != capacity.Merged && (stateOf(&m) == capacity.Merged || m.State == "locked")
		}
	}
	if !answered { // GitLab says that nothing exists, as it does when the token lost the project
		if err := s.gitlab.Ping(ctx); err != nil {
			return nil, err
		}
	}
	if o.Seen != nil {
		sight.Commit = o.Seen.Commit
	}
	switch {
	case t.accepted == "", t.accepted == sight.Commit, sight.Unrecorded: // nothing new, or not sure
	case merged != nil && t.accepted == merged.MergedSHA:
		sight.Commit = t.accepted
	default:
		var recorded bool
		var err error
		if recorded, sight.Unrecorded, err = s.cameWith(ctx, o, t.accepted); err != nil {
			return nil, err
		}
		if !sight.Unrecorded {
			sight.ByHand = !recorded && (merged == nil || merged.MergedSHA != "") // else nothing to compare
			sight.Commit = t.accepted
		}
	}
	sight.Made = t.made
	if o.Seen != nil && o.Seen.Made != "" {
		sight.Recreated = t.made != "" && t.made != o.Seen.Made
		sight.MadeAgain = sight.Recreated || o.Seen.MadeAgain && sight.Commit == o.Seen.Commit
		if t.made == "" {
			sight.Made = o.Seen.Made
		}
	}
	if sight.MadeAgain && sight.Phase == capacity.Ready {
		sight.Conditions[2].Message += " It was made again (" + sight.Made + "), because it had been removed: nothing that it held is left."
	}
	return sight, nil
}

// cameWith says whether a request for this name brought a commit to main, and whether the registry
// lacks a merge that did: any request can have been opened again and merged.
func (s *Server) cameWith(ctx context.Context, o *store.Observed, commit string) (recorded, unrecorded bool, err error) {
	found, err := s.gitlab.CameWith(ctx, commit)
	if err != nil {
		return false, false, err
	}
	var branches []string
	for i := range found {
		if m := &found[i]; s.gitlab.Own(m) && stateOf(m) != capacity.Closed { // else somebody took the commit of a refused one
			branches = append(branches, m.SourceBranch)
		}
	}
	// Of any owner: the last commit of the file can be from another one of the name.
	requests, err := store.RequestsOf(ctx, s.database, int64(s.config.GitLab.ProjectID), branches)
	if err != nil {
		return false, false, databaseError(err)
	}
	for _, branch := range branches {
		r, known := requests[branch]
		if !known || targetOf(nil, "", &r).state != capacity.Merged {
			unrecorded = true
		} else if r.Kind == o.Kind && r.Name == o.Name { // else somebody added a commit to the request for another name
			recorded = true
		}
	}
	return recorded, unrecorded, nil
}

// known is nil for a time that nobody said.
func known(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
