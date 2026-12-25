package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/upstream"
)

const (
	// shortcut: 4 at once, each of about 7 calls, keep up with several hundred Capacities that are
	// observed once a minute; skip GitLab while the head of main is the same when there are more.
	observing    = 4
	observeEvery = time.Second // when none is due
)

// observeDue observes the Capacities that are due, whether an agent asks or not, until ctx is done.
func (s *Server) observeDue(ctx context.Context) {
	said := ""
	for ctx.Err() == nil {
		found, err := s.observeNext(ctx)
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

// observeNext observes the Capacity that is due first, and says whether there was one. The error is
// the database's. A stop of the server does not cut it off.
func (s *Server) observeNext(ctx context.Context) (found bool, err error) {
	defer func() {
		if p := recover(); p != nil { // the others still have to be observed
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	// From before the lease, so that the work ends before the lease does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.requestLimit)
	defer cancel()
	o, err := store.LeaseObservation(ctx, s.database)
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
	f := capacity.Facts{Action: t.action, State: t.state, ExecutionSource: k.Executes, AvailableSource: k.Provides}
	if o.EndedAt != nil {
		// Its name, its file and its resources can be another's by now.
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
	if status.Phase == capacity.Released && k.Remains != "" {
		status.Conditions[2].Message += " " + k.Remains
	}
	for i := range status.Conditions { // PostgreSQL has no place for a NUL, which a provider's message could have
		status.Conditions[i].Message = strings.ReplaceAll(status.Conditions[i].Message, "\x00", "")
	}
	sight.Phase, sight.Reason, sight.Conditions = status.Phase, status.Reason, status.Conditions
	sight.OnMain, sight.Parameters = t.onMain, t.parameters
	sight.Resources = append(sight.Resources, f.Resources...)
	if t.pipeline != nil {
		sight.PipelineID, sight.PipelineURL = t.pipeline.ID, s.reachable(t.pipeline.WebURL)
	}

	// That of an open request can have been merged since the follower looked.
	open := t.state == capacity.Open
	unrecorded := open && latest.MergeRequest == 0
	if submitted := o.LatestSubmitted(); submitted != nil {
		m, err := s.gitlab.MergeRequest(ctx, submitted.MergeRequest)
		if err != nil && !errors.Is(err, upstream.ErrNotFound) {
			return nil, err
		}
		sight.Request, sight.Plan, sight.Mergeability = submitted.ID, "none", "checking"
		if err == nil && m.Merges(submitted.Branch) { // else GitLab was built again
			sight.Plan, sight.Mergeability = planOf(&m), mergeabilityOf(&m)
			unrecorded = unrecorded || open && stateOf(&m) == capacity.Merged
		}
	}
	explained := ""
	if merged != nil {
		explained = merged.MergedSHA
	}
	if o.Seen != nil {
		sight.Commit = o.Seen.Commit
	}
	switch {
	case t.accepted == "", merged != nil && explained == "": // nothing to compare
	case t.accepted == explained:
		sight.Commit = t.accepted
	case unrecorded:
		sight.Unrecorded = true
	default:
		sight.ByHand = t.accepted != sight.Commit
		sight.Commit = t.accepted
	}
	return sight, nil
}
