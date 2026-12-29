package store

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// Takeover is what GitLab knows, for an administrator to record.
type Takeover struct {
	ProjectID int64
	Since     time.Time // where the follower goes on from
	Known     []Known   // in this order
	Unknown   []Past    // in the order in which they were made
	// Files has the files on main by the id of their Capacity, with the request that brought them,
	// or nil while nobody looked.
	Files map[string]*Past
	// Ways has how each of these files was made. A Capacity without one is recorded without a way: its merge
	// request names none, so it is from before the ways were recorded.
	Ways map[string]capacity.Way
	// Owners has whom each of these files names, by id or by name, or "" when it cannot be read.
	Owners map[string]string
	// UIDs has the id of the Capacity that each of these files says, or "" for format 1.
	UIDs map[string]string
	// Placements are those of the configuration.
	Placements map[string]capacity.Placement
	// Looked is the Unexplained for which Files was filled: what was recorded since is newer than Files.
	Looked map[string]string
	// Named has the ids of the agents that an administrator gives for names in records without an id.
	Named map[string]string
}

// Known is what GitLab says of a request that the registry has.
type Known struct {
	RequestID string
	Status    string // when GitLab was read
	MergeRequest
}

// Past is a request that GitLab knows.
type Past struct {
	capacity.Record
	MergeRequest // Number is 0 when only its commit on main is known
	CommitSHA    string
}

// Taken is what an import recorded, or would.
type Taken struct {
	Recorded []string // one line each
	Left     []string // what cannot be as GitLab has it, and why
	// The Capacities whose file on main nothing explains, and that have no request in Files, each with
	// the last request of its name and the state of that.
	Unexplained map[string]string
}

// AllRequests returns every request, the oldest first.
func AllRequests(ctx context.Context, pool *pgxpool.Pool) ([]Request, error) {
	return requests(ctx, pool, "ORDER BY r.created_at")
}

var errNotApplied = errors.New("not applied")

// Import brings the requests of the registry to their state in GitLab and adds those that it
// lacks, all or none. Without apply it does the same and takes it back.
func Import(ctx context.Context, pool *pgxpool.Pool, t Takeover, apply bool) (*Taken, error) {
	i := importer{Takeover: t, agents: map[string]Agent{}, made: map[string]bool{}, taken: Taken{Unexplained: map[string]string{}}}
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := keepOut(ctx, pool, tx); err != nil {
			return err
		}
		i.tx = tx
		if err := i.run(ctx); err != nil {
			return err
		}
		if !apply {
			return errNotApplied
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNotApplied) {
		return nil, err
	}
	return &i.taken, nil
}

// patience is how long a server that runs may take to finish what it writes. PostgreSQL ends whoever
// waits in a deadlock after a second, unless told otherwise: that must not be the administrator.
const patience = 400 * time.Millisecond

// clearWay ends the connections of the server's role that conn waits for, whatever they hold, until
// it is stopped. The servers should be stopped; one that is not, or whoever has its password, could
// hold a lock for ever.
func clearWay(ctx context.Context, pool *pgxpool.Pool, conn *pgx.Conn) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var watch sync.WaitGroup
	waiting := conn.PgConn().PID()
	watch.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(patience):
			}
			// Without its error: the lock then says that it cannot be had.
			_, _ = pool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
				WHERE usename = 'a2p_server' AND pid = ANY (pg_blocking_pids($1))`, waiting)
		}
	})
	return func() {
		cancel()
		watch.Wait()
	}
}

// keepOut makes the servers wait until the end of the transaction.
func keepOut(ctx context.Context, pool *pgxpool.Pool, tx pgx.Tx) error {
	defer clearWay(ctx, pool, tx.Conn())()
	// Against rows that are locked too. The server's role has no right to a lock like this one.
	_, err := tx.Exec(ctx, "LOCK TABLE capacity, request, follower IN EXCLUSIVE MODE")
	return err
}

type importer struct {
	Takeover
	tx     pgx.Tx
	taken  Taken
	agents map[string]Agent // by the id of a record, else by its name
	made   map[string]bool  // the ids of those that were unknown, and of the Capacities that were
}

func (i *importer) recorded(format string, args ...any) {
	i.taken.Recorded = append(i.taken.Recorded, fmt.Sprintf(format, args...))
}

func (i *importer) left(format string, args ...any) {
	i.taken.Left = append(i.taken.Left, fmt.Sprintf(format, args...))
}

func (i *importer) run(ctx context.Context) error {
	for _, k := range i.Known {
		if err := i.update(ctx, k); err != nil {
			return fmt.Errorf("request %s: %w", k.RequestID, err)
		}
	}
	all := slices.Clone(i.Unknown)
	for _, id := range slices.Sorted(maps.Keys(i.Files)) {
		p := i.Files[id]
		if p == nil {
			continue
		}
		known, err := firstRequest(ctx, i.tx, "WHERE r.id = $1", p.ID())
		if err != nil {
			return err
		}
		if known == nil { // else the registry says whose it is, whatever the agent is called now
			all = append(all, *p)
		}
	}
	// Those with an id first: a record without one can name an agent that they bring back.
	for _, withID := range []bool{true, false} {
		for _, p := range all {
			if (p.AgentID != "") == withID {
				if err := i.agent(ctx, &p); err != nil {
					return err
				}
			}
		}
	}
	for _, p := range i.Unknown {
		if err := i.add(ctx, &p); err != nil {
			return fmt.Errorf("merge request %d: %w", p.Number, err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(i.Files)) {
		if err := i.file(ctx, id); err != nil {
			return fmt.Errorf("%s on main: %w", id, err)
		}
	}
	for id, way := range i.Ways {
		k, name := capacity.ParseID(id)
		if _, err := i.tx.Exec(ctx, "UPDATE capacity SET module = $1, format = $2, placement = $3 WHERE kind = $4 AND name = $5 AND ended_at IS NULL AND uid = ANY ($6)",
			way.Module, way.Format, way.Placement, k.Name, name, slices.Collect(maps.Keys(i.made))); err != nil {
			return err
		}
	}
	used, err := collect[struct{ Placement string }](ctx, i.tx, "SELECT DISTINCT placement FROM capacity WHERE uid = ANY ($1) ORDER BY 1", slices.Collect(maps.Keys(i.made)))
	if err != nil {
		return err
	}
	for _, u := range used {
		if err := use(ctx, i.tx, i.Placements[u.Placement]); err != nil {
			return err
		}
	}
	// Also back: what changes from now on is read again.
	_, err = i.tx.Exec(ctx, `
		INSERT INTO follower (project_id, since) VALUES ($1, $2)
		ON CONFLICT (project_id) DO UPDATE SET since = excluded.since`, i.ProjectID, i.Since)
	return err
}

// update brings a request that the registry has to its state in GitLab, as the follower would.
func (i *importer) update(ctx context.Context, k Known) error {
	r, err := lockRequest(ctx, i.tx, k.RequestID)
	if err != nil {
		return err
	}
	// That there is no merge request says nothing any more once a server that runs has made it.
	if k.UpdatedAt.IsZero() && r.Status != k.Status {
		return nil
	}
	before := *r
	if r.ProjectID != i.ProjectID {
		// The number and the times are those of the other project.
		if _, err := i.tx.Exec(ctx, `
			UPDATE request SET project_id = $2, gitlab_updated_at = NULL, merge_request = coalesce(NULLIF($3, 0), merge_request),
			       merge_request_url = CASE WHEN $3 = 0 THEN merge_request_url ELSE $4 END
			 WHERE id = $1`, r.ID, i.ProjectID, k.Number, k.URL); err != nil {
			return err
		}
		r.GitLabUpdatedAt = nil
	}
	conflict, err := r.follow(ctx, i.tx, &k.MergeRequest)
	if err != nil {
		return err
	}
	if conflict {
		i.left("request %s: merge request %d is %s, and another request or agent has the place of %s", r.ID, k.Number, k.State, capacity.ID(r.Kind, r.Name))
	}
	if r, err = firstRequest(ctx, i.tx, "WHERE r.id = $1", r.ID); err != nil {
		return err
	}
	if before.Status != r.Status || before.ProjectID != r.ProjectID {
		i.recorded("request %s: %s of %s by %s, %s in project %d, was %s in project %d", r.ID, r.Action, capacity.ID(r.Kind, r.Name), r.AgentName,
			r.Status, r.ProjectID, before.Status, before.ProjectID)
	}
	return nil
}

// agent finds the agent of a record, or makes it again.
func (i *importer) agent(ctx context.Context, p *Past) error {
	key := p.agentKey()
	if _, ok := i.agents[key]; ok {
		return nil
	}
	find := func(condition, value string) (*Agent, error) {
		found, err := collect[Agent](ctx, i.tx, "SELECT "+agentColumns+" FROM "+agentTables+" WHERE "+condition, value)
		if err != nil || len(found) == 0 {
			return nil, err
		}
		return &found[0], nil
	}
	if id, ok := i.Named[p.Agent]; ok && p.AgentID == "" {
		if other := i.recordOf(func(q *Past) bool { return q.AgentID == id }); other != nil { // which can make it again
			if err := i.agent(ctx, other); err != nil {
				return err
			}
			i.agents[key] = i.agents[id]
			return nil
		}
		a, err := find("a.id = $1", id)
		if err != nil {
			return err
		}
		if a == nil {
			return fmt.Errorf("there is no agent %q, given for %s", id, p.Agent)
		}
		i.agents[key] = *a
		return nil
	}
	if p.AgentID == "" {
		a, err := find("a.name = $1", p.Agent)
		if err != nil {
			return err
		}
		var id string
		if a != nil {
			id = a.ID
		}
		former, err := collect[struct{ Holder string }](ctx, i.tx, `
			SELECT DISTINCT a.id || ', now ' || coalesce(a.name, 'without a name') AS holder FROM event e JOIN agent a ON a.id = e.agent_id
			 WHERE e.category = 'administration' AND a.id <> $2 AND e.data->'before'->>'name' = $1 ORDER BY 1`, p.Agent, id)
		if err != nil {
			return err
		}
		if len(former) > 0 {
			return fmt.Errorf("%s: its record names the agent %q, without an id, and another agent had this name before: %v. Say whose it is with --agent %s=ID", p.source(), p.Agent, former, p.Agent)
		}
		if a == nil {
			return fmt.Errorf("%s: its record names the agent %q, without an id, and there is none of this name. If it has another name now, say which one it is with --agent %s=ID, else create it first",
				p.source(), p.Agent, p.Agent)
		}
		if i.made[a.ID] { // its events are lost, which would say whether another one had the name before
			return fmt.Errorf("%s: its record names the agent %q, without an id. Another record says that %s had this name later. If it is the same agent, say so with --agent %s=%s",
				p.source(), p.Agent, a.ID, p.Agent, a.ID)
		}
		if other := i.recordOf(func(q *Past) bool { return q.Agent == p.Agent && q.AgentID != "" && q.AgentID != a.ID }); other != nil {
			return fmt.Errorf("%s: its record names the agent %q, without an id, which is %s here and %s in the record of %s. Say whose it is with --agent %s=ID",
				p.source(), p.Agent, a.ID, other.AgentID, other.source(), p.Agent)
		}
		i.agents[key] = *a
		return nil
	}
	a, err := find("a.id = $1", p.AgentID)
	if err != nil {
		return err
	}
	if a != nil {
		i.agents[key] = *a
		return nil
	}
	a = &Agent{ID: p.AgentID, Name: p.Agent, Owner: "unknown", Status: Suspended}
	if taken, err := find("a.name = $1", a.Name); err != nil {
		return err
	} else if taken != nil {
		a.Name = "recovered-" + p.AgentID[len(agentPrefix):][:8]
	}
	if err := a.check(); err != nil {
		return fmt.Errorf("agent %s: %w", a.ID, err)
	}
	if _, err := i.tx.Exec(ctx, "INSERT INTO agent (id, name, owner, description, status) VALUES ($1, $2, $3, $4, $5)", a.ID, a.Name, a.Owner, a.Description, a.Status); err != nil {
		return a.explain(err)
	}
	if err := administered(ctx, i.tx, a.ID, AgentImported, "", a.Status, &change{After: a.fields()}); err != nil {
		return err
	}
	i.agents[key], i.made[a.ID] = *a, true
	i.recorded("agent %s: again as %s, suspended, without a profile, a policy or a token; its records name it %s", a.ID, a.Name, p.Agent)
	return nil
}

// recordOf returns a record from GitLab, or nil.
func (i *importer) recordOf(wanted func(*Past) bool) *Past {
	for n := range i.Unknown {
		if wanted(&i.Unknown[n]) {
			return &i.Unknown[n]
		}
	}
	for _, id := range slices.Sorted(maps.Keys(i.Files)) {
		if p := i.Files[id]; p != nil && wanted(p) {
			return p
		}
	}
	return nil
}

func (p *Past) agentKey() string {
	if p.AgentID != "" {
		return p.AgentID
	}
	return p.Agent
}

// source is where the request was found.
func (p *Past) source() string {
	if p.Number != 0 {
		return fmt.Sprintf("merge request %d", p.Number)
	}
	return "commit " + p.CommitSHA
}

// add records a request that the registry lacks, on the Capacity that it was for.
func (i *importer) add(ctx context.Context, p *Past) error {
	id, a, name := p.ID(), i.agents[p.agentKey()], p.Capacity
	if known, err := firstRequest(ctx, i.tx, "WHERE r.id = $1", id); err != nil {
		return err
	} else if known != nil { // a running server was faster, or the record was copied
		if known.Branch != p.Branch {
			i.left("%s: has the record of request %s, which has the branch %q", p.source(), id, known.Branch)
		}
		return nil
	}
	status := map[capacity.ChangeState]string{capacity.Open: Submitted, capacity.Merged: Merged, capacity.Closed: Rejected}[p.State]

	// GitLab's order is the order in which the servers accepted: whoever made a later request saw
	// that the earlier ones left the place. If not, the file on main has the last word.
	living, err := latest(ctx, i.tx, p.Kind, p.Name)
	if err != nil {
		return err
	}
	newer := false
	if living != nil {
		if err := i.tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM request WHERE capacity_uid = $1 AND coalesce(submitted_at, created_at) > $2)",
			living.CapacityUID, p.SubmittedAt).Scan(&newer); err != nil {
			return err
		}
	}
	uid, ended, reason := "", false, p.Reason
	if p.Action == capacity.Create && p.UID != "" { // an import made it of a later request, when this one could not be read
		made, err := collect[struct{ Same bool }](ctx, i.tx, "SELECT kind = $2 AND name = $3 AND agent_id = $4 AS same FROM capacity WHERE uid = $1", p.UID, p.Kind, p.Name, a.ID)
		if err != nil {
			return err
		}
		if len(made) > 0 && !made[0].Same {
			i.left("%s: has the id of another Capacity, %s", p.source(), p.UID)
			return nil
		}
		if len(made) > 0 {
			uid = p.UID
		}
	}
	switch {
	case uid != "":
	case p.Action == capacity.Create && living != nil && (newer || living.isOpen() && status == Rejected):
		ended = true
	case p.Action == capacity.Create && living != nil:
		if err := i.yield(ctx, living, NameUnavailable); err != nil {
			return err
		}
		reason := placeTaken
		if living.Action == capacity.Create && !living.wasMerged() { // it was refused, and left nothing
			reason = Rejected
		}
		if err := living.end(ctx, i.tx, reason); err != nil {
			return err
		}
		ended = status == Rejected
	case p.Action == capacity.Create:
		ended = status == Rejected
	case living != nil && living.AgentID == a.ID && (p.UID == "" || p.UID == living.CapacityUID):
		uid = living.CapacityUID
	default: // its creation is unknown, or the Capacity ended
		ended = living != nil
		former, err := collect[struct{ UID string }](ctx, i.tx, `SELECT uid FROM capacity WHERE kind = $1 AND name = $2 AND agent_id = $3 AND ($4 = '' OR uid = $4)
			ORDER BY created_at DESC LIMIT 1`, p.Kind, p.Name, a.ID, p.UID)
		if err != nil {
			return err
		}
		if len(former) > 0 {
			uid = former[0].UID
		}
	}
	if ended && status == Submitted {
		status, reason = Rejected, NameUnavailable
	}
	if status == Submitted && uid != "" {
		open, err := firstRequest(ctx, i.tx, "WHERE r.capacity_uid = $1 AND "+requestIsOpen, uid)
		switch {
		case err != nil:
			return err
		case open == nil:
		case newer:
			status, reason = Rejected, ChangeInProgress
		default:
			if err := i.yield(ctx, open, ChangeInProgress); err != nil {
				return err
			}
		}
	}
	if status == Rejected && p.State == capacity.Open {
		i.left("%s: its %s of %s by %s is open, and recorded as rejected: %s", p.source(), p.Action, name, a.Name, reason)
	} else if ended && status == Merged {
		i.left("%s: its %s of %s by %s was merged, and is recorded as past: the name belongs to %s", p.source(), p.Action, name, a.Name, living.AgentName)
	}

	decided := &p.DecidedAt
	switch {
	case status == Submitted:
		decided = nil
	case p.DecidedAt.IsZero():
		now := time.Now()
		decided = &now
	}
	made := uid == ""
	if made {
		if uid = p.UID; uid == "" {
			uid = newID(capacityPrefix)
		}
		var end *time.Time
		if ended {
			end = decided
		}
		if _, err := i.tx.Exec(ctx, `INSERT INTO capacity (uid, kind, name, agent_id, created_at, ended_at, module, format, placement)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, 0), coalesce(NULLIF($9, ''), 'local'))`,
			uid, p.Kind, p.Name, a.ID, p.SubmittedAt, end, p.Module, p.Format, p.Placement); err != nil {
			return err
		}
		i.made[uid] = true
	}
	key, err := hex.DecodeString(p.Request)
	if err != nil {
		return err
	}
	fingerprint, err := hex.DecodeString(p.Fingerprint)
	if err != nil {
		return err
	}
	// A key that was used again meanwhile, for lack of this request, stays with that other one.
	if _, err := i.tx.Exec(ctx, `
		INSERT INTO request (id, capacity_uid, agent_id, actor_type, actor_id, action, parameters, previous_parameters, key_digest, fingerprint,
		                     status, reason, project_id, branch, commit_sha, merge_request, merge_request_url, gitlab_updated_at,
		                     submitted_at, decided_at, decided_by, merged_sha, created_at)
		VALUES ($1, $2, $3, CASE WHEN $20 = '' THEN 'import' ELSE 'administrator' END, coalesce(NULLIF($20, ''), session_user), $4, $5,
		        (SELECT parameters FROM request WHERE capacity_uid = $2 AND status IN ('merged', 'succeeded', 'failed') AND action <> 'release'
		          ORDER BY decided_at DESC LIMIT 1),
		        CASE WHEN EXISTS (SELECT FROM request WHERE agent_id = $3 AND key_digest = $6 AND status <> 'not_submitted') THEN NULL ELSE NULLIF($6::bytea, '') END, NULLIF($7::bytea, ''),
		        $8, NULLIF($9, ''), $10, $11, NULLIF($12, ''), NULLIF($13, 0), NULLIF($14, ''), $15, $16, $17, NULLIF($18, ''), NULLIF($19, ''), $16)`,
		id, uid, a.ID, p.Action, p.Parameters, key, fingerprint, status, reason, i.ProjectID, p.Branch, p.CommitSHA, p.Number, p.URL,
		orNull(p.UpdatedAt), p.SubmittedAt, decided, p.DecidedBy, p.MergedSHA, p.Administrator); err != nil {
		return err
	}
	r, err := firstRequest(ctx, i.tx, "WHERE r.id = $1", id)
	if err != nil {
		return err
	}
	if made {
		if err := r.recorded(ctx, i.tx, act{eventType: CapacityImported, category: administration, to: r.lives(), data: details{Commit: p.CommitSHA}}); err != nil {
			return err
		}
		i.recorded("capacity %s: of %s, %s", name, a.Name, r.lives())
		if ended && (p.Action != capacity.Create || status != Rejected) {
			if err := r.losePlace(ctx, i.tx); err != nil {
				return err
			}
		}
	}
	if err := r.recorded(ctx, i.tx, act{eventType: RequestImported, category: administration, to: status, data: struct {
		Kind       string              `json:"kind"`
		Name       string              `json:"name"`
		Action     string              `json:"action"`
		Parameters capacity.Parameters `json:"parameters"`
		details
	}{r.Kind, r.Name, r.Action, r.Parameters, details{Branch: r.Branch, Commit: p.CommitSHA, MergeRequest: p.Number, URL: p.URL, Reason: reason}}}); err != nil {
		return err
	}
	i.recorded("request %s: %s of %s by %s, %s, from %s", id, p.Action, name, a.Name, status, p.source())
	if status != Merged {
		return nil
	}
	if err := r.supersede(ctx, i.tx); err != nil {
		return err
	}
	return r.projectMerge(ctx, i.tx)
}

func (r *Request) wasMerged() bool {
	return !r.isOpen() && r.Status != Rejected && r.Status != NotSubmitted
}

func (r *Request) lives() string {
	if r.EndedAt != nil {
		return "ended"
	}
	return "living"
}

// yield closes an open request when a later one shows that it had been closed: it was opened again
// since, which the follower would not take over either.
func (i *importer) yield(ctx context.Context, r *Request, reason string) error {
	if !r.isOpen() {
		return nil
	}
	i.left("request %s: its %s of %s by %s is open in GitLab, and recorded as rejected: a later request has its place", r.ID, r.Action, capacity.ID(r.Kind, r.Name), r.AgentName)
	return r.decided(ctx, i.tx, Rejected, &MergeRequest{Reason: reason},
		act{eventType: RequestRejected, category: gitlabObservation, data: details{Branch: r.Branch, MergeRequest: r.MergeRequest, Reason: reason}})
}

// file lets the Capacity of a file on main live, unless its name has another owner.
func (i *importer) file(ctx context.Context, id string) error {
	k, name := capacity.ParseID(id)
	living, err := latest(ctx, i.tx, k.Name, name)
	if err != nil {
		return err
	}
	// Not one that was released, or not accepted yet, or of another agent than the file names.
	owner := i.Owners[id]
	who := owner
	if a, ok := i.agents[owner]; ok { // a name, of whom the records or the administrator say
		who = a.ID
	}
	explained := living != nil && (i.UIDs[id] == "" || i.UIDs[id] == living.CapacityUID) && (who == "" || who == living.AgentID || who == living.AgentName) && (living.Action != capacity.Release || !living.wasMerged()) && (living.Action != capacity.Create || !living.isOpen())
	if explained {
		return nil
	}
	last := ""
	if living != nil {
		last = living.ID + " " + living.Status
	}
	p := i.Files[id]
	if p == nil {
		i.taken.Unexplained[id] = last
		return nil
	}
	if i.Looked[id] != last {
		i.left("%s: a server recorded something of it while GitLab was read: import again", id)
		return nil
	}
	r, err := firstRequest(ctx, i.tx, "WHERE r.id = $1", p.ID())
	if err != nil {
		return err
	}
	// The place is that of whose file is there.
	if living != nil && !living.isOpen() && (r == nil || r.CapacityUID != living.CapacityUID) {
		if err := living.end(ctx, i.tx, placeTaken); err != nil {
			return err
		}
		i.recorded("capacity %s: of %s, ended, since its file on main is not of it", id, living.AgentName)
		living = nil
	}
	if r == nil {
		if err := i.add(ctx, p); err != nil {
			return err
		}
		if r, err = firstRequest(ctx, i.tx, "WHERE r.id = $1", p.ID()); err != nil {
			return err
		}
		if living, err = latest(ctx, i.tx, k.Name, name); err != nil {
			return err
		}
	}
	disagree := func() {
		if capacity.IsAgentID(owner) && owner != r.AgentID {
			i.left("%s: its file on main names %s, and the request that brought it is of %s: nobody can use it", id, owner, r.AgentName)
		}
	}
	if living != nil {
		if living.CapacityUID != r.CapacityUID {
			i.left("%s: its file on main is of %s, and the name belongs to %s", id, r.AgentName, living.AgentName)
			return nil
		}
		disagree()
		return nil
	}
	disagree()
	if !r.wasMerged() { // main is the last word
		if _, err := i.tx.Exec(ctx, `
			UPDATE request r SET key_digest = NULL WHERE id = $1 AND status = 'not_submitted' AND EXISTS (
			       SELECT FROM request WHERE agent_id = r.agent_id AND key_digest = r.key_digest AND status <> 'not_submitted')`, r.ID); err != nil {
			return err
		}
		if err := r.decided(ctx, i.tx, Merged, &p.MergeRequest, act{eventType: RequestMerged, category: gitlabObservation, data: details{Branch: r.Branch, Commit: p.MergedSHA}}); err != nil {
			return err
		}
		if err := r.supersede(ctx, i.tx); err != nil {
			return err
		}
	}
	if err := r.revive(ctx, i.tx); err != nil {
		return err
	}
	i.recorded("capacity %s: of %s, living again, since its file is on main", id, r.AgentName)
	return r.recorded(ctx, i.tx, act{eventType: CapacityImported, category: administration, from: "ended", to: "living", data: details{Commit: p.MergedSHA}})
}
