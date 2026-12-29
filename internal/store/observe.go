package store

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

const (
	// NotObserved is the reason of the phase of a Capacity that nobody looked at yet.
	NotObserved = "not_observed"
	// placeTaken is that of one that ended since another one has its name. Nobody looked at what it left.
	placeTaken = "place_taken"
)

// Observation is what was last seen of a Capacity, besides its phase.
type Observation struct {
	OnMain     bool                 `json:"on_main"`
	Parameters capacity.Parameters  `json:"parameters"` // nil when a2p does not understand the file
	Conditions []capacity.Condition `json:"conditions"`
	Resources  []capacity.Resource  `json:"resources"`
	// Projected are the conditions that follow of what was recorded since, which nobody has seen.
	Projected []capacity.Condition `json:"projected,omitempty"`
	// Commit is the last one of the file that was compared with the requests.
	Commit string `json:"commit,omitempty"`
	// Request is the one whose merge request the next two are about.
	Request      string `json:"request,omitempty"`
	Plan         string `json:"plan,omitempty"`
	Mergeability string `json:"mergeability,omitempty"`
	// EvidenceAt is when an engine wrote down what was read, nil when everything was read live.
	EvidenceAt *time.Time `json:"evidence_at,omitempty"`
	// Made is when that was made which holds what the Capacity keeps, as its engine said it last. MadeAgain says that it
	// was another time before, and that the file did not change since: what it held is lost.
	Made      string `json:"made,omitempty"`
	MadeAgain bool   `json:"made_again,omitempty"`
}

// Observed is a Capacity as it was last seen.
type Observed struct {
	UID                string
	AgentID, AgentName string
	Kind, Name         string
	EndedAt            *time.Time
	capacity.Way
	Phase, Reason string
	Seen          *Observation // nil before the first one
	ObservedAt    time.Time    // when it began, or when the Capacity was made
	Error         string       // of the last attempt, if it failed
	Number        int64        // of the observation, and the proof of its lease
	Now           time.Time    // when this was read
	// Requests has the open one first, then the latest. What was never submitted counts as never
	// asked for.
	Requests []Request `db:"-"`
}

const observedColumns = `c.uid, c.agent_id, a.name AS agent_name, c.kind, c.name, c.ended_at, ` + wayColumns + `, coalesce(c.phase, '') AS phase,
	coalesce(c.reason, '') AS reason, c.observation AS seen, coalesce(c.observed_at, c.created_at) AS observed_at,
	coalesce(c.observation_error, '') AS error, c.observation_number AS number, now() AS now`

// Latest returns the open request, else the latest one, or nil.
func (o *Observed) Latest() *Request { return o.first(func(*Request) bool { return true }) }

// LatestMerged returns the request that main has, or nil.
func (o *Observed) LatestMerged() *Request { return o.first((*Request).wasMerged) }

// LatestSubmitted returns the latest request that has a merge request, or nil.
func (o *Observed) LatestSubmitted() *Request {
	return o.first(func(r *Request) bool { return r.MergeRequest != 0 && r.SubmittedAt != nil })
}

// OnMain returns the parameters that main had last, as far as this request says.
func (r *Request) OnMain() capacity.Parameters {
	if r.Action == capacity.Release || r.Action == capacity.Change && !r.wasMerged() {
		return r.PreviousParameters
	}
	return r.Parameters
}

func (o *Observed) first(wanted func(*Request) bool) *Request {
	for i := range o.Requests {
		if wanted(&o.Requests[i]) {
			return &o.Requests[i]
		}
	}
	return nil
}

func (o *Observed) readRequests(ctx context.Context, db querier) (err error) {
	o.Requests, err = requests(ctx, db, "WHERE r.capacity_uid = $1 AND r.status <> 'not_submitted' ORDER BY "+latestFirst, o.UID)
	return err
}

// snapshot reads a Capacity and its requests as they were at one time: a merge that is recorded in
// between would be shown beside the phase of before.
func snapshot(ctx context.Context, pool *pgxpool.Pool, read func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, read)
}

// OwnCapacity returns this agent's Capacity of this name, the living one or else the last that
// ended, or nil when it never had one that was submitted.
func OwnCapacity(ctx context.Context, pool *pgxpool.Pool, agentID, kind, name string) (o *Observed, err error) {
	err = snapshot(ctx, pool, func(tx pgx.Tx) error {
		found, err := collect[Observed](ctx, tx, "SELECT "+observedColumns+` FROM capacity c JOIN agent a ON a.id = c.agent_id
			WHERE c.agent_id = $1 AND c.kind = $2 AND c.name = $3
			  AND EXISTS (SELECT FROM request WHERE capacity_uid = c.uid AND status <> 'not_submitted')
			ORDER BY coalesce(c.ended_at, 'infinity') DESC LIMIT 1`, agentID, kind, name)
		if err != nil || len(found) == 0 {
			return err
		}
		o = &found[0]
		return o.readRequests(ctx, tx)
	})
	return o, err
}

// LivingCapacities returns those of this agent, in the order of their names.
func LivingCapacities(ctx context.Context, pool *pgxpool.Pool, agentID string) ([]Observed, error) {
	var living []Observed
	var all []Request
	err := snapshot(ctx, pool, func(tx pgx.Tx) (err error) {
		living, err = collect[Observed](ctx, tx, "SELECT "+observedColumns+` FROM capacity c JOIN agent a ON a.id = c.agent_id
			WHERE c.agent_id = $1 AND c.ended_at IS NULL ORDER BY c.kind COLLATE "C", c.name COLLATE "C"`, agentID)
		if err != nil {
			return err
		}
		all, err = requests(ctx, tx, "WHERE c.agent_id = $1 AND c.ended_at IS NULL AND r.status <> 'not_submitted' ORDER BY "+latestFirst, agentID)
		return err
	})
	of := map[string]*Observed{}
	for i := range living {
		of[living[i].UID] = &living[i]
	}
	for _, r := range all {
		if o := of[r.CapacityUID]; o != nil {
			o.Requests = append(o.Requests, r)
		}
	}
	return slices.DeleteFunc(living, func(o Observed) bool { return len(o.Requests) == 0 }), err
}

// LeaseObservation takes the Capacity that is due first for one observation, or returns nil when
// none is that the program can read, as for Lease. Its requests are read after the observation began.
func LeaseObservation(ctx context.Context, pool *pgxpool.Pool, ways capacity.Ways) (*Observed, error) {
	taken, err := collect[Observed](ctx, pool, `
		WITH c AS (
		  UPDATE capacity SET observation_lease_until = now() + $1::interval, observation_number = observation_number + 1
		   WHERE uid = (SELECT uid FROM capacity c
		                 WHERE `+readable(2)+` AND next_observation_at <= now() AND (observation_lease_until IS NULL OR observation_lease_until <= now())
		                   AND observation_number < 1000000000000 -- as in the CHECK
		                 ORDER BY next_observation_at LIMIT 1 FOR NO KEY UPDATE SKIP LOCKED)
		  RETURNING *)
		SELECT `+observedColumns+` FROM c JOIN agent a ON a.id = c.agent_id`, lease, ways)
	if err != nil || len(taken) == 0 {
		return nil, err
	}
	return &taken[0], taken[0].readRequests(ctx, pool)
}

// Unread counts the living Capacities of a module, a format and a placement.
type Unread struct {
	capacity.Way
	Capacities int
}

// Unreadable returns those that a program cannot read.
func Unreadable(ctx context.Context, pool *pgxpool.Pool, ways capacity.Ways) ([]Unread, error) {
	return collect[Unread](ctx, pool, "SELECT "+wayColumns+", count(*) AS capacities FROM capacity c WHERE c.ended_at IS NULL AND ("+readable(1)+
		") IS NOT TRUE GROUP BY 1, 2, 3 ORDER BY 1, 2, 3", ways)
}

// Sight is what an observation found.
type Sight struct {
	Phase, Reason string
	Observation
	// Recreated is a MadeAgain that nobody saw before.
	Recreated bool
	// The file has a commit that no request explains.
	ByHand bool
	// GitLab has a merge that the registry does not know yet: whose execution was seen is not sure.
	Unrecorded bool
	// The execution that was the evidence, and the pipeline when it is one.
	Run
	PipelineID int
}

// Run is an execution of a request, as its engine says it. A time that is not known is nil.
type Run struct {
	RunID       string     `json:"run_id,omitzero"`
	RunURL      string     `json:"run_url,omitzero"`
	RunRevision string     `json:"run_revision,omitzero"` // the commit it worked on
	RunBeganAt  *time.Time `json:"run_began_at,omitzero"`
	RunEndedAt  *time.Time `json:"run_ended_at,omitzero"`
}

// RecordObservation records what a leased observation found, with an event for each difference, and
// what follows for the requests and the Capacity. When a request changed since the observation
// began, nothing is recorded, and the Capacity is due again. After the end of the lease nothing is
// recorded either: what was read is too old, whether or not another server looked since.
func RecordObservation(ctx context.Context, pool *pgxpool.Pool, leased *Observed, s *Sight) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		now, err := collect[Observed](ctx, tx, "SELECT "+observedColumns+` FROM capacity c JOIN agent a ON a.id = c.agent_id
			WHERE c.uid = $1 AND c.observation_number = $2 AND c.observation_lease_until > now() FOR NO KEY UPDATE OF c`, leased.UID, leased.Number)
		if err != nil {
			return err
		}
		if len(now) == 0 {
			return ErrLeaseLost
		}
		o := &now[0]
		if err := o.readRequests(ctx, tx); err != nil {
			return err
		}
		if (o.EndedAt == nil) != (leased.EndedAt == nil) || !slices.EqualFunc(o.Requests, leased.Requests, func(a, b Request) bool {
			return a.ID == b.ID && a.Status == b.Status
		}) {
			_, err := tx.Exec(ctx, `
				UPDATE capacity SET observation_lease_until = NULL, next_observation_at = CASE WHEN ended_at IS NULL THEN now() ELSE next_observation_at END
				 WHERE uid = $1`, o.UID)
			return err
		}
		return o.record(ctx, tx, leased.Now, s)
	})
}

// staleAfter is two missed observations at the slowest.
const staleAfter = 3 * time.Minute

// Stale says whether what was seen is too old to be said of a Capacity that lives.
func (o *Observed) Stale() bool {
	return o.EndedAt == nil && o.Seen != nil && o.Now.Sub(o.ObservedAt) > staleAfter
}

// TrueAt is when that was true which is said of a Capacity: when it was observed, or, when an engine wrote it
// down before, when it did.
func (o *Observed) TrueAt() time.Time {
	if o.Seen != nil && o.Seen.EvidenceAt != nil && o.Seen.EvidenceAt.Before(o.ObservedAt) {
		return *o.Seen.EvidenceAt
	}
	return o.ObservedAt
}

func (o *Observed) record(ctx context.Context, tx pgx.Tx, began time.Time, s *Sight) error {
	latest, merged := o.Latest(), o.LatestMerged()
	about := merged // what was seen is what became of it, not of one that nobody merged
	if about == nil {
		about = latest
	}
	if about != nil { // else it was never asked for
		if err := about.differences(ctx, tx, o.Seen, began, s); err != nil {
			return err
		}
		if err := about.setPhase(ctx, tx, capacity.Status{Phase: s.Phase, Reason: s.Reason, Conditions: s.Conditions}, began); err != nil {
			return err
		}
	}
	if merged != nil && !s.Unrecorded {
		if err := merged.conclude(ctx, tx, s); err != nil {
			return err
		}
	}
	// After a change every 5 seconds, then less and less often.
	if _, err := tx.Exec(ctx, `
		UPDATE capacity SET observation = $2, observed_at = $3, observation_lease_until = NULL, observation_failures = 0, observation_error = NULL,
		       next_observation_at = CASE WHEN ended_at IS NULL THEN now() + interval '1 second' * least(60, greatest(5, extract(epoch FROM
		         now() - greatest(phase_since, (SELECT max(updated_at) FROM request WHERE capacity_uid = capacity.uid)))::float8 / 10)) END
		 WHERE uid = $1`, o.UID, s.Observation, began); err != nil {
		return err
	}
	if s.Phase == capacity.Released && !s.Unrecorded && o.EndedAt == nil && latest != nil && !latest.isOpen() {
		return about.end(ctx, tx, capacity.Released)
	}
	return nil
}

// RetryObservation ends the lease of an observation that could not be completed. What was seen
// before stays, and the next one is due after 5, 10, 20, 40, then 60 seconds.
func RetryObservation(ctx context.Context, pool *pgxpool.Pool, leased *Observed, errorClass string) error {
	_, err := pool.Exec(ctx, `
		UPDATE capacity SET observation_lease_until = NULL, observation_error = $3, observation_failures = least(observation_failures + 1, 1000000000),
		       next_observation_at = now() + least(60, 5 * 2 ^ least(observation_failures, 4)) * interval '1 second'
		 WHERE uid = $1 AND observation_number = $2 AND observation_lease_until > now()`, leased.UID, leased.Number, errorClass)
	return err
}

type conditionChange struct {
	capacity.Condition
	PreviousStatus string `json:"previous_status,omitempty"`
	PreviousReason string `json:"previous_reason,omitempty"`
}

type resourceChange struct {
	capacity.Resource
	PreviousState capacity.ResourceState `json:"previous_state,omitempty"`
}

// differences adds an event for each provider that says something else than before. A message
// alone does not count: it names the newest pipeline.
func (r *Request) differences(ctx context.Context, tx pgx.Tx, before *Observation, began time.Time, s *Sight) error {
	type difference struct {
		ObservedAt time.Time         `json:"observed_at"`
		Conditions []conditionChange `json:"conditions,omitempty"`
		Resources  []resourceChange  `json:"resources,omitempty"`
		Recreated  bool              `json:"recreated,omitempty"`
	}
	if before == nil {
		before = &Observation{}
	}
	var sources []string
	of := map[string]*difference{}
	by := func(source string) *difference {
		if of[source] == nil {
			sources = append(sources, source)
			of[source] = &difference{ObservedAt: began}
		}
		return of[source]
	}
	for _, c := range s.Conditions {
		changed := conditionChange{Condition: c}
		if i := slices.IndexFunc(before.Conditions, func(b capacity.Condition) bool { return b.Type == c.Type }); i >= 0 {
			changed.PreviousStatus, changed.PreviousReason = before.Conditions[i].Status, before.Conditions[i].Reason
		}
		again := s.Recreated && c.Type == "Available" // its message says it to the agent
		if changed.PreviousStatus != c.Status || changed.PreviousReason != c.Reason || again {
			if message := []rune(c.Message); len(message) > 1000 {
				changed.Message = string(message[:1000])
			}
			d := by(c.Source)
			d.Conditions, d.Recreated = append(d.Conditions, changed), again || d.Recreated
		}
	}
	for _, resource := range s.Resources {
		changed := resourceChange{Resource: resource}
		if i := slices.IndexFunc(before.Resources, func(b capacity.Resource) bool { return b.Kind == resource.Kind && b.Name == resource.Name }); i >= 0 {
			changed.PreviousState = before.Resources[i].State
		}
		if changed.PreviousState != resource.State {
			d := by(s.Conditions[2].Source)
			d.Resources = append(d.Resources, changed)
		}
	}
	for _, source := range sources {
		if err := r.recorded(ctx, tx, act{eventType: CapacityObserved, category: providerObservation, source: source, data: of[source]}); err != nil {
			return err
		}
	}
	if !s.ByHand {
		return nil
	}
	var known bool // from before its end, when it lives again
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM event WHERE capacity_uid = $1 AND type = $2 AND new_state = $3)",
		r.CapacityUID, DesiredStateChanged, s.Commit).Scan(&known); err != nil || known {
		return err
	}
	nobodys := Request{AgentID: r.AgentID, CapacityUID: r.CapacityUID}
	return nobodys.recorded(ctx, tx, act{eventType: DesiredStateChanged, category: gitlabObservation, from: before.Commit, to: s.Commit})
}

// setPhase changes the phase of the Capacity of a request, with an event when it or its reason is
// another one.
func (r *Request) setPhase(ctx context.Context, tx pgx.Tx, s capacity.Status, began time.Time) error {
	var phase, reason string
	if err := tx.QueryRow(ctx, "SELECT coalesce(phase, ''), coalesce(reason, '') FROM capacity WHERE uid = $1", r.CapacityUID).Scan(&phase, &reason); err != nil {
		return err
	}
	if phase == s.Phase && reason == s.Reason {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE capacity SET phase = $2, reason = $3, phase_since = now() WHERE uid = $1", r.CapacityUID, s.Phase, s.Reason); err != nil {
		return err
	}
	if reason == NotObserved {
		phase, reason = "", ""
	}
	// Whose word made the phase.
	source := s.Conditions[2].Source
	switch {
	case began.IsZero() || s.Phase == capacity.Requested || s.Phase == capacity.Rejected: // nobody else was asked
		source = s.Conditions[0].Source
	case s.Conditions[1].Reason == s.Reason:
		source = s.Conditions[1].Source
	}
	return r.recorded(ctx, tx, act{eventType: CapacityPhaseChanged, category: lifecycle, source: source, from: phase, to: s.Phase, data: struct {
		ObservedAt     time.Time `json:"observed_at,omitzero"`
		Reason         string    `json:"reason"`
		PreviousReason string    `json:"previous_reason,omitempty"`
	}{began, s.Reason, reason}})
}

// conclude says what became of the latest merged request, once the evidence is there.
func (r *Request) conclude(ctx context.Context, tx pgx.Tx, s *Sight) error {
	done := map[string]string{capacity.Create: capacity.Ready, capacity.Change: capacity.Ready, capacity.Release: capacity.Released}[r.Action]
	e, status, reason := RequestSucceeded, Succeeded, ""
	if r.Status == Succeeded && r.RunEndedAt == nil && r.RunID == s.RunID && s.RunEndedAt != nil { // all was there before the job ended
		_, err := tx.Exec(ctx, "UPDATE request SET run_ended_at = $2 WHERE id = $1", r.ID, s.RunEndedAt)
		return err
	}
	if r.Status != Merged && r.Status != Failed { // what comes later is of other requests too
		return nil
	}
	if s.RunID != "" || r.Status == Failed && s.Phase == done { // the one that failed did not do it, and nobody says which did
		if _, err := tx.Exec(ctx, "UPDATE request SET run_id = NULLIF($2, ''), run_url = NULLIF($3, ''), run_revision = NULLIF($4, ''), run_began_at = $5, run_ended_at = $6 WHERE id = $1",
			r.ID, s.RunID, s.RunURL, s.RunRevision, s.RunBeganAt, s.RunEndedAt); err != nil {
			return err
		}
	}
	switch {
	case s.Phase == capacity.Failed:
		e, status, reason = RequestFailed, Failed, s.Reason
	case s.Phase != done:
		return nil
	}
	pipelineURL := ""
	if s.PipelineID != 0 {
		pipelineURL = s.RunURL
	}
	if _, err := tx.Exec(ctx, "UPDATE request SET reason = NULLIF($2, ''), pipeline_id = NULLIF($3, 0), pipeline_url = NULLIF($4, '') WHERE id = $1",
		r.ID, reason, s.PipelineID, pipelineURL); err != nil || r.Status == status {
		return err
	}
	return r.move(ctx, tx, status, act{eventType: e, category: lifecycle, data: struct {
		Reason   string `json:"reason,omitempty"`
		Pipeline int    `json:"pipeline,omitempty"`
		URL      string `json:"url,omitempty"`
		Run
	}{reason, s.PipelineID, pipelineURL, s.Run}})
}

// project records what follows of an act on a creation without a look: that it waits for the owner,
// or that the owner refused it.
func (r *Request) project(ctx context.Context, tx pgx.Tx, state capacity.ChangeState) error {
	f := capacity.Facts{Action: capacity.Create, State: state}
	var readable bool
	if f.ExecutionSource, f.AvailableSource, readable = sourcesOf(tx, r.Way); !readable {
		f.ExecutionSource, f.AvailableSource = "gitlab", "gitlab" // which alone says that nothing was accepted
	}
	s, _ := capacity.Decide(f)
	if err := r.setPhase(ctx, tx, s, time.Time{}); err != nil {
		return err
	}
	// What is known of its merge request stays.
	_, err := tx.Exec(ctx, "UPDATE capacity SET observation = coalesce(observation, '{}') || $2, observed_at = now() WHERE uid = $1", r.CapacityUID, struct {
		OnMain     bool                 `json:"on_main"`
		Parameters capacity.Parameters  `json:"parameters"`
		Conditions []capacity.Condition `json:"conditions"`
		Resources  []capacity.Resource  `json:"resources"`
	}{false, r.Parameters, s.Conditions, []capacity.Resource{}})
	return err
}

// projectMerge records what follows of a merge without a look: that main waits to be executed. What
// was last seen of the file and of the resources stays, with its time. An observation that saw the
// merge before it was recorded knows better, and what was never observed stays so.
func (r *Request) projectMerge(ctx context.Context, tx pgx.Tx) error {
	found, err := collect[Observed](ctx, tx, "SELECT "+observedColumns+" FROM capacity c JOIN agent a ON a.id = c.agent_id WHERE c.uid = $1 AND c.ended_at IS NULL", r.CapacityUID)
	if err != nil || len(found) == 0 || found[0].Seen == nil {
		return err
	}
	o := &found[0]
	if err := o.readRequests(ctx, tx); err != nil {
		return err
	}
	if merged := o.LatestMerged(); merged == nil || merged.ID != r.ID { // it is noticed after a later one
		return nil
	}
	onMain := r.Action != capacity.Release
	if onMain && o.Seen.OnMain && maps.Equal(o.Seen.Parameters, r.Parameters) ||
		!onMain && !o.Seen.OnMain && o.Phase != capacity.Provisioning { // else its creation was not seen on main yet
		return nil
	}
	f := capacity.Facts{OnMain: onMain, Action: r.Action, State: capacity.Merged, Execution: capacity.Awaiting, ExecutionMessage: "It was merged. Nobody has looked at its execution yet."}
	var readable bool
	if f.ExecutionSource, f.AvailableSource, readable = sourcesOf(tx, r.Way); !readable {
		return nil // a server that can read it says what follows
	}
	s, _ := capacity.Decide(f)
	s.Conditions[2].Message = "Nobody has looked at the resources since the merge."
	if err := r.setPhase(ctx, tx, s, time.Time{}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE capacity SET observation = observation || $2 WHERE uid = $1", r.CapacityUID, map[string]any{"projected": s.Conditions})
	return err
}

// leaveName says how a Capacity ended whose name was found free: nothing is left of it.
func (r *Request) leaveName(ctx context.Context, tx pgx.Tx) error {
	f := capacity.Facts{Action: r.Action, State: capacity.Merged, Execution: capacity.Executed, ExecutionMessage: "Its name was found free."}
	f.ExecutionSource, f.AvailableSource, _ = sourcesOf(tx, r.Way)
	s, _ := capacity.Decide(f)
	return r.lastWord(ctx, tx, s)
}

// losePlace is the last word on a Capacity that ended without a look: its name is another one's, whose
// file and resources a look would find.
func (r *Request) losePlace(ctx context.Context, tx pgx.Tx) error {
	const nobody = "Another Capacity has its name since. Nobody has looked "
	s := capacity.Status{Phase: capacity.Released, Reason: placeTaken, Conditions: []capacity.Condition{
		{Type: "Accepted", Status: "False", Reason: "not_on_main", Message: "Its file is not on main any more.", Source: "gitlab"},
		{Type: "Applied", Status: "Unknown", Reason: placeTaken, Message: nobody + "at the execution of its removal."},
		{Type: "Available", Status: "Unknown", Reason: placeTaken, Message: nobody + "for what is left of its resources."},
	}}
	s.Conditions[1].Source, s.Conditions[2].Source, _ = sourcesOf(tx, r.Way)
	return r.lastWord(ctx, tx, s)
}

func (r *Request) lastWord(ctx context.Context, tx pgx.Tx, s capacity.Status) error {
	if err := r.setPhase(ctx, tx, s, time.Time{}); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE capacity SET observation = $2::jsonb || coalesce(observation, '{}') || $3, next_observation_at = CASE WHEN $4 THEN next_observation_at END WHERE uid = $1", r.CapacityUID,
		Observation{Parameters: r.OnMain(), Conditions: []capacity.Condition{}}, map[string]any{"on_main": false, "resources": []capacity.Resource{}, "projected": s.Conditions}, s.Reason != placeTaken)
	return err
}
