package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/upstream"
)

const (
	deliverers   = 4               // at once, so that one that GitLab lets wait does not hold up the others
	deliverEvery = 5 * time.Second // when none is due
	// How often, and at least for how long, GitLab refuses a merge request before it is for good.
	refusalLimit = 5
	refusalTime  = 5 * time.Minute
)

// Why a request ended without a merge request, or its merge request without a decision.
const (
	mainChanged      = "main_changed"
	branchAltered    = "branch_altered"
	agentInactive    = "agent_inactive"
	gitlabRefused    = "gitlab_refused"
	mergeRequestGone = "merge_request_gone"
)

var errMergeRequestRefused = errors.New("GitLab refuses the merge request")

// databaseError marks an error of the store that is not an answer as the database's failure.
func databaseError(err error) error {
	if _, refused := errors.AsType[*store.Refused](err); err == nil || refused {
		return err
	}
	for _, answer := range []error{store.ErrKeyReused, store.ErrAgentChanged, store.ErrReadAgain, store.ErrOutcomeUnknown, store.ErrLeaseLost} {
		if errors.Is(err, answer) {
			return err
		}
	}
	return fmt.Errorf("database: %w: %w", upstream.ErrUnavailable, err)
}

// lasting is a context for what must be recorded of a call, also when its time is over.
func (s *Server) lasting(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), s.databaseLimit)
}

// deliverDue delivers the requests that no call is working on, until ctx is done.
func (s *Server) deliverDue(ctx context.Context) {
	for ctx.Err() == nil {
		if s.deliverNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(deliverEvery):
		}
	}
}

// deliverNext makes one attempt for the request that is due first, and says whether there was
// one. A stop of the server does not cut it off.
func (s *Server) deliverNext(ctx context.Context) (found bool) {
	log := s.log
	defer func() {
		if p := recover(); p != nil { // the other requests still have to go out
			log.Error("panic", "value", fmt.Sprint(p))
			found = false
		}
	}()
	// From before the lease, so that the work ends before the lease does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.requestLimit)
	defer cancel()
	r, err := store.Lease(ctx, s.database, int64(s.config.GitLab.ProjectID), "", s.modules.Ways())
	if err != nil {
		log.Warn("upstream", "error", databaseError(err).Error())
	}
	if r == nil {
		return false
	}
	log = log.With("request_id", r.CorrelationID, "agent", r.AgentName)
	if r.ActorType == "administrator" {
		log = log.With("administrator", r.ActorID)
	}
	s.deliver(ctx, log, r)
	outcome := "completed"
	switch r.Status {
	case store.Queued:
		return true
	case store.NotSubmitted:
		outcome = r.Reason
	}
	log.Info("write", "action", r.Action, "capacity", capacity.ID(r.Kind, r.Name), "outcome", outcome, "merge_request", r.MergeRequest)
	return true
}

// deliver makes one attempt to bring a leased request to GitLab, and leaves in r what became of
// it. It stays queued when the attempt failed.
func (s *Server) deliver(ctx context.Context, log *slog.Logger, r *store.Request) {
	log = log.With("request", r.ID)
	err := s.attempt(ctx, log, r)
	if err == nil {
		return
	}
	log.Warn("upstream", "error", err.Error())
	if errors.Is(err, store.ErrLeaseLost) {
		return // it is another attempt's now
	}
	class := "upstream_refused"
	refused := errors.Is(err, errMergeRequestRefused)
	switch {
	case refused:
		class = "merge_request_refused"
	case errors.Is(err, upstream.ErrConflict):
		class = "merge_request_conflict"
	case errors.Is(err, upstream.ErrUnavailable):
		class = "upstream_unavailable"
	}
	ctx, cancel := s.lasting(ctx)
	defer cancel()
	// Not recorded: the lease ends by itself.
	if err := store.RetryLater(ctx, s.database, r, class, refused); err != nil {
		log.Warn("upstream", "error", databaseError(err).Error())
	}
}

// attempt can follow one that was cut off at any point: the table is in the design of
// add-request-registry.
func (s *Server) attempt(ctx context.Context, log *slog.Logger, r *store.Request) error {
	record, commit, err := s.written(r)
	if err != nil {
		return err
	}
	if r.Attempts > 1 {
		if m, err := s.mergeRequestOf(ctx, r.Branch); err != nil {
			return err
		} else if m != nil {
			return s.delivered(ctx, r, s.decision(m))
		}
		// Somebody can have merged the branch without the server. GitLab would then make another
		// commit, which changes nothing.
		if found, err := s.foundOnMain(ctx, r); found || err != nil {
			return err
		}
		if r.ActorType == "agent" && r.AgentStatus != store.Active {
			if _, exists, err := s.gitlab.Difference(ctx, r.Branch); err != nil {
				return err
			} else if !exists {
				return s.giveUp(ctx, log, r, agentInactive)
			}
		}
	}

	// Nobody has looked at the file for an administrator, and it can be another agent's.
	if r.ActorType == "administrator" {
		t := targetOf(capacity.Lookup(r.Kind), r.Name, r)
		if err := s.readFile(ctx, log, t); err != nil {
			return err
		}
		if capacity.IsAgentID(t.owner) && t.owner != r.AgentID {
			return s.giveUp(ctx, log, r, mainChanged)
		}
	}

	sha, err := s.gitlab.CreateCommit(ctx, commit)
	if errors.Is(err, upstream.ErrInvalid) {
		difference, exists, err := s.gitlab.Difference(ctx, r.Branch)
		if err != nil {
			return err
		}
		if !exists {
			return s.giveUp(ctx, log, r, mainChanged)
		}
		if ours, err := s.isOnly(ctx, difference, commit, r.ID); err != nil {
			return err
		} else if !ours {
			return s.giveUp(ctx, log, r, branchAltered)
		}
		sha = difference.Commits[0].ID
	} else if err != nil {
		return err
	}
	if err := store.RecordCommit(ctx, s.database, r, sha); err != nil {
		return databaseError(err)
	}

	remains := ""
	if r.Action == capacity.Release {
		remains = s.left(targetOf(capacity.Lookup(r.Kind), r.Name, r))
	}
	m, err := s.gitlab.CreateMergeRequest(ctx, r.Branch, record.Title(), record.Description(remains))
	switch {
	case errors.Is(err, upstream.ErrConflict):
		found, lookup := s.mergeRequestOf(ctx, r.Branch)
		if lookup != nil {
			return lookup
		}
		if found == nil {
			log.Error("the branch of a request has a merge request that the server did not make", "branch", r.Branch)
			return err
		}
		m = *found
	case errors.Is(err, upstream.ErrInvalid):
		if r.Refusals+1 >= refusalLimit && r.RefusedSince != nil && time.Since(*r.RefusedSince) >= refusalTime {
			return s.giveUp(ctx, log, r, gitlabRefused)
		}
		return fmt.Errorf("%w: %w", errMergeRequestRefused, err)
	case err != nil:
		return err
	}
	return s.delivered(ctx, r, s.decision(&m))
}

func errUnknownKind(kind string) error {
	return fmt.Errorf("this program does not know the kind %q", kind)
}

// written returns what GitLab gets for a request.
func (s *Server) written(r *store.Request) (capacity.Record, gitlab.Commit, error) {
	record := capacity.Record{
		Capacity: capacity.ID(r.Kind, r.Name), Kind: r.Kind, Name: r.Name, Action: r.Action,
		Agent: r.AgentName, AgentID: r.AgentID, RequestID: r.ID, Parameters: r.Parameters,
		Request: hex.EncodeToString(r.KeyDigest), Fingerprint: hex.EncodeToString(r.Fingerprint),
	}
	author, email := r.AgentName, r.AgentID+"@a2p.invalid"
	if r.ActorType == "administrator" {
		record.Administrator = r.ActorID
		author, email = r.ActorID, r.ActorID+"@administrator.a2p.invalid"
	}
	k := capacity.Lookup(r.Kind)
	if k == nil {
		return record, gitlab.Commit{}, errUnknownKind(r.Kind)
	}
	module, order := s.modules.Named(r.Module), s.modules.Order(k, r.Name, r.Way)
	order.UID, order.Owner, order.Parameters, order.Settings = r.CapacityUID, r.AgentID, r.Parameters, r.Settings
	if r.Format > 1 { // else it is as the code has it, and a record is as it always was
		record.Module, record.Placement, record.Format, record.UID = r.Module, r.Placement, r.Format, r.CapacityUID
	}
	commit := gitlab.Commit{
		Branch: r.Branch, Message: record.CommitMessage(), AuthorName: author, AuthorEmail: email,
		Action: map[string]string{capacity.Create: "create", capacity.Change: "update", capacity.Release: "delete"}[r.Action],
		Path:   module.File(order),
	}
	if r.Action == capacity.Release {
		return record, commit, nil
	}
	content, err := module.Render(order)
	commit.Content = string(content)
	return record, commit, err
}

// isOnly says whether a branch adds to main the commit of a request and nothing else. The
// server gives its name to the merge request, so a message is not enough.
func (s *Server) isOnly(ctx context.Context, d gitlab.Difference, c gitlab.Commit, requestID string) (bool, error) {
	if len(d.Commits) != 1 || len(d.Files) != 1 || !capacity.IsCommitOf(d.Commits[0].Message, requestID) {
		return false, nil
	}
	file := d.Files[0]
	if file.NewPath != c.Path || file.OldPath != c.Path || file.New != (c.Action == "create") || file.Deleted != (c.Action == "delete") {
		return false, nil
	}
	if file.Deleted {
		return true, nil
	}
	content, ok, err := s.gitlab.FileOf(ctx, c.Branch, c.Path)
	return ok && bytes.Equal(content, []byte(c.Content)), err
}

func (s *Server) delivered(ctx context.Context, r *store.Request, m store.MergeRequest) error {
	ctx, cancel := s.lasting(ctx)
	defer cancel()
	now, err := store.RecordDelivery(ctx, s.database, r, m)
	if err != nil {
		return databaseError(err)
	}
	*r = *now
	return nil
}

// giveUp ends a request that GitLab will never have, unless main has it already.
func (s *Server) giveUp(ctx context.Context, log *slog.Logger, r *store.Request, reason string) error {
	if found, err := s.foundOnMain(ctx, r); found || err != nil {
		return err
	}
	ctx, cancel := s.lasting(ctx)
	defer cancel()
	if err := store.GiveUp(ctx, s.database, r, reason); err != nil {
		return databaseError(err)
	}
	r.Status, r.Reason = store.NotSubmitted, reason
	level := slog.LevelWarn
	if reason == branchAltered {
		level = slog.LevelError
	}
	log.Log(ctx, level, "a request was not submitted", "reason", reason, "branch", r.Branch)
	return nil
}

func (s *Server) foundOnMain(ctx context.Context, r *store.Request) (bool, error) {
	c, err := s.commitOnMain(ctx, r)
	if err != nil || c == nil {
		return false, err
	}
	return true, s.delivered(ctx, r, store.MergeRequest{Branch: r.Branch, State: capacity.Merged, DecidedAt: c.CommittedAt, MergedSHA: c.ID})
}

// commitOnMain returns the commit of a request on main, or nil. It is there without a merge
// request when somebody merged the branch in another way, or built GitLab again from a copy. A
// commit that came with a merge request of another branch only says that it is of the request.
func (s *Server) commitOnMain(ctx context.Context, r *store.Request) (*gitlab.ListedCommit, error) {
	k := capacity.Lookup(r.Kind)
	if k == nil {
		return nil, errUnknownKind(r.Kind)
	}
	if !s.modules.Reads(r.Way) {
		return nil, errUnreadable
	}
	commits, err := s.gitlab.FileCommits(ctx, s.modules.Named(r.Module).File(s.modules.Order(k, r.Name, r.Way)))
	for _, c := range commits {
		if !capacity.IsCommitOf(c.Message, r.ID) {
			continue
		}
		if c.ID == r.CommitSHA {
			return &c, nil
		}
		all, err := s.gitlab.CameWith(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		if len(all) == 0 || slices.ContainsFunc(all, func(m gitlab.MergeRequest) bool { return m.Merges(r.Branch) }) {
			return &c, nil
		}
	}
	return nil, err
}

// mergeRequestOf returns the merge request of a branch, or nil.
func (s *Server) mergeRequestOf(ctx context.Context, branch string) (*gitlab.MergeRequest, error) {
	all, err := s.gitlab.MergeRequestsOf(ctx, branch)
	return theOne(all), err
}

// theOne returns the merge request that counts of those of a branch, or nil. GitLab makes several
// when the answer to the first was lost, and to merge one merges all: the merged one counts, else
// the open one, else the first that was made. Its update is the last of them all: the answer is as
// new as that, also when another one counted before.
func theOne(all []gitlab.MergeRequest) *gitlab.MergeRequest {
	rank := map[capacity.ChangeState]int{capacity.Merged: 2, capacity.Open: 1}
	var counts *gitlab.MergeRequest
	var updated time.Time
	for i := range all {
		m := &all[i]
		if m.UpdatedAt.After(updated) {
			updated = m.UpdatedAt
		}
		if counts == nil || rank[stateOf(m)] > rank[stateOf(counts)] || rank[stateOf(m)] == rank[stateOf(counts)] && m.Number < counts.Number {
			counts = m
		}
	}
	if counts != nil {
		counts.UpdatedAt = updated
	}
	return counts
}

func stateOf(m *gitlab.MergeRequest) capacity.ChangeState {
	switch m.State {
	case "merged":
		return capacity.Merged
	case "closed":
		return capacity.Closed
	}
	return capacity.Open // also locked, which is a merge under way
}

// decision is what the registry keeps of a merge request.
func (s *Server) decision(m *gitlab.MergeRequest) store.MergeRequest {
	d := store.MergeRequest{
		Branch: m.SourceBranch, Number: m.Number, URL: s.reachable(m.WebURL), SubmittedAt: m.CreatedAt, State: stateOf(m), UpdatedAt: m.UpdatedAt,
	}
	switch d.State {
	case capacity.Merged:
		d.DecidedAt, d.DecidedBy, d.MergedSHA = m.MergedAt, m.MergeUser.Username, m.MergedSHA()
	case capacity.Closed:
		d.DecidedAt, d.DecidedBy = m.ClosedAt, m.ClosedBy.Username
	}
	return d
}

// settle records what the owner decided meanwhile of open requests, and says whether there was
// anything.
func (s *Server) settle(ctx context.Context, log *slog.Logger, open []store.Request) (bool, error) {
	project := int64(s.config.GitLab.ProjectID)
	var decided []store.MergeRequest
	for i := range open {
		r := &open[i]
		if r.MergeRequest == 0 || r.ProjectID != project {
			continue
		}
		m, err := s.mergeRequestOf(ctx, r.Branch)
		if err != nil {
			return false, err
		}
		var d store.MergeRequest
		if m != nil {
			d = s.decision(m)
		} else if d, err = s.unlisted(ctx, r); err != nil {
			return false, err
		}
		if d.State != capacity.Open {
			decided = append(decided, d)
		}
	}
	if len(decided) == 0 {
		return false, nil
	}
	unsettled, err := store.RecordDecisions(ctx, s.database, project, time.Time{}, decided...)
	for _, u := range unsettled {
		s.logConflict(log, u)
	}
	return true, databaseError(err)
}

// unlisted is what became of a submitted request whose branch has no merge request of the server.
// For a queued one that is not on main it says closed, which the registry does not record.
func (s *Server) unlisted(ctx context.Context, r *store.Request) (store.MergeRequest, error) {
	d := store.MergeRequest{Branch: r.Branch, State: capacity.Closed, Reason: mergeRequestGone}
	if r.MergeRequest != 0 {
		// Made with an account that the server had before?
		m, err := s.gitlab.MergeRequest(ctx, r.MergeRequest)
		if err != nil && !errors.Is(err, upstream.ErrNotFound) {
			return d, err
		}
		if err == nil && m.Merges(r.Branch) {
			return s.decision(&m), nil
		}
	}
	c, err := s.commitOnMain(ctx, r)
	if c != nil {
		d.State, d.Reason, d.DecidedAt, d.MergedSHA = capacity.Merged, "", c.CommittedAt, c.ID
	}
	return d, err
}

func (s *Server) logConflict(log *slog.Logger, u store.Unsettled) {
	log.Error("a merge request was opened again, and another request or agent has its place", "branch", u.Branch, "merge_request", u.Number, "state", u.State)
}
