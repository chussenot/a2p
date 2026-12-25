package server

import (
	"context"
	"fmt"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/store"
)

const (
	// With the 10 seconds that a call may take, a decision is known well within 30.
	followEvery = 5 * time.Second
	// GitLab can show a change after another one that it dates later.
	followOverlap = time.Minute
)

// follower records what the owner decides in GitLab, whether an agent asks or not.
type follower struct {
	*Server
	// The merge requests that a round had something to say of, by number, with the update it was
	// about: the overlap shows each again and again.
	noted map[int]time.Time
}

// follow records the owner's decisions until ctx is done.
func (s *Server) follow(ctx context.Context) {
	f, said := follower{s, map[int]time.Time{}}, ""
	for ctx.Err() == nil {
		message := ""
		if err := f.round(ctx); err != nil {
			message = err.Error()
		}
		if message != said && message != "" && ctx.Err() == nil { // once, however long it lasts
			s.log.Warn("upstream", "error", message)
		}
		said = message
		select {
		case <-ctx.Done():
		case <-time.After(followEvery):
		}
	}
}

// round reads all that was updated since the place in the registry. Each page is recorded with the
// next place, so what a round did not get to is read by the next one, of any server.
func (f *follower) round(ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	limited, cancel := f.lasting(ctx)
	defer cancel()
	since, err := store.FollowFrom(limited, f.database, int64(f.config.GitLab.ProjectID))
	if err != nil {
		return databaseError(err)
	}
	for page := 1; ; {
		found, err := f.gitlab.UpdatedMergeRequests(ctx, since, page)
		if err != nil {
			return err
		}
		whole, err := f.record(ctx, found)
		if err != nil || !whole || len(found) < gitlab.PageSize {
			return err
		}
		// From the last one on, and not the next page: what is updated meanwhile leaves its page, and
		// the others move up.
		if last := found[len(found)-1].UpdatedAt; last.After(since) {
			since, page = last, 1
		} else {
			page++
		}
	}
}

// record records a page, the oldest update first, and says whether that was all of it.
func (f *follower) record(ctx context.Context, page []gitlab.MergeRequest) (whole bool, err error) {
	project := int64(f.config.GitLab.ProjectID)
	var branches []string
	for _, m := range page {
		branches = append(branches, m.SourceBranch)
	}
	limited, cancel := f.lasting(ctx)
	defer cancel()
	requests, err := store.RequestsOf(limited, f.database, project, branches)
	if err != nil {
		return false, databaseError(err)
	}

	whole = true
	var failed error
	failing := map[string]bool{} // the Capacities of which GitLab could not tell something
	failures := 0
	var next time.Time
	var decided []store.MergeRequest
	for i := range page {
		m := &page[i]
		r, known := requests[m.SourceBranch]
		switch state := stateOf(m); {
		case !f.gitlab.Own(m), known && r.GitLabUpdatedAt != nil && !m.UpdatedAt.After(*r.GitLabUpdatedAt):
		case known && failing[capacity.ID(r.Kind, r.Name)]: // what comes after must not be recorded before
		case !known:
			decided = append(decided, f.decision(m))
		// GitLab writes who decided, and when, a moment after the state: the next round has it.
		case (state == capacity.Merged && m.MergedAt.IsZero() || state == capacity.Closed && m.ClosedAt.IsZero()) && f.note(m.Number, m.UpdatedAt):
			whole = false
		// Unless this one is merged, another one of the branch can be the one that counts.
		case state == capacity.Closed || state == capacity.Open && m.Number != r.MergeRequest:
			counts, err := f.mergeRequestOf(ctx, m.SourceBranch)
			if err != nil {
				// The others are recorded all the same, and the place stays before this one.
				// shortcut: while it lasts, only one page is read; go on past it if GitLab ever fails for one branch for long.
				if failed == nil {
					failed = err
				}
				failing[capacity.ID(r.Kind, r.Name)] = true
				failures++
				whole = failures < 3 // else GitLab is away
				break
			}
			if counts == nil { // deleted since
				counts = m
			}
			decided = append(decided, f.decision(counts))
		default:
			decided = append(decided, f.decision(m))
		}
		if !whole {
			break
		}
		if failed == nil {
			next = m.UpdatedAt.Add(-followOverlap)
		}
	}
	// A clock of GitLab that was ahead for a while must not carry the place with it.
	if latest := time.Now().Add(-followOverlap); next.After(latest) {
		next = latest
	}

	limited, cancel = f.lasting(ctx)
	defer cancel()
	unsettled, err := store.RecordDecisions(limited, f.database, project, next, decided...)
	if err != nil {
		return false, databaseError(err)
	}
	for _, u := range unsettled {
		if u.Known {
			f.logConflict(f.log, u)
		} else if f.note(u.Number, u.UpdatedAt) {
			f.log.Error("GitLab has a merge request of the server that the registry does not know: a2p registry import records it",
				"branch", u.Branch, "merge_request", u.Number, "state", u.State)
		}
	}
	return whole && failed == nil, failed
}

// note says whether this is the first round that meets this update of a merge request.
func (f *follower) note(number int, updated time.Time) bool {
	if f.noted[number].Equal(updated) {
		return false
	}
	f.noted[number] = updated
	return true
}
