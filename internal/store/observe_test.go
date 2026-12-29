package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

func (t *requestTest) take(server *pgxpool.Pool) *store.Observed {
	t.Helper()
	o, err := store.LeaseObservation(t.Context(), server, ways)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// due makes every living Capacity due, and those that ended with a phase to be found.
func (t *requestTest) due() {
	t.sql("UPDATE capacity SET next_observation_at = now() - interval '1 second', observation_lease_until = NULL WHERE next_observation_at IS NOT NULL")
}

// sight is what an observation finds when this is so.
func sight(f capacity.Facts) *store.Sight {
	f.ExecutionSource, f.AvailableSource = "gitlab", "kubernetes"
	s, _ := capacity.Decide(f)
	return &store.Sight{Phase: s.Phase, Reason: s.Reason, PipelineID: 12, Run: store.Run{RunID: "12", RunURL: "https://gitlab.example/12", RunRevision: "c12"}, Observation: store.Observation{
		OnMain: f.OnMain, Conditions: s.Conditions, Resources: append([]capacity.Resource{}, f.Resources...), Commit: "c1",
	}}
}

func resource(state capacity.ResourceState) []capacity.Resource {
	return []capacity.Resource{{Kind: "Namespace", Name: "x", State: state, Health: capacity.Working}}
}

var (
	ready    = capacity.Facts{OnMain: true, Execution: capacity.Executed, Resources: resource(capacity.Matching)}
	awaiting = capacity.Facts{OnMain: true, Execution: capacity.Awaiting, Resources: resource(capacity.Absent)}
	failed   = capacity.Facts{OnMain: true, Execution: capacity.NotExecuted, Resources: resource(capacity.Absent)}
	drifted  = capacity.Facts{OnMain: true, Execution: capacity.Executed, Resources: resource(capacity.Absent)}
	released = capacity.Facts{Action: capacity.Release, State: capacity.Merged, Execution: capacity.Executed, Resources: resource(capacity.Absent)}
	removing = capacity.Facts{Action: capacity.Release, State: capacity.Merged, Execution: capacity.Awaiting, Resources: resource(capacity.Matching)}
)

func (t *requestTest) record(o *store.Observed, s *store.Sight) {
	t.Helper()
	if err := store.RecordObservation(t.Context(), t.server, o, s); err != nil {
		t.Fatal(err)
	}
}

// observe makes one observation of the only Capacity that is due.
func (t *requestTest) observe(f capacity.Facts) {
	t.Helper()
	t.due()
	o := t.take(t.server)
	if o == nil {
		t.Fatal("none is due")
	}
	t.record(o, sight(f))
}

func (t *requestTest) capacity(columns string) string {
	t.Helper()
	return value(t.T, t.admin, "SELECT concat_ws(' ', "+columns+") FROM capacity ORDER BY created_at DESC LIMIT 1")
}

// in is how many seconds from now the next observation is due.
func (t *requestTest) in() string {
	t.Helper()
	return value(t.T, t.admin, "SELECT round(extract(epoch FROM next_observation_at - now()))::text FROM capacity")
}

func TestObservationsAreShared(t0 *testing.T) {
	t := newRequestTest(t0)
	for i := range 3 {
		t.merged(t.ask(t.alice, capacity.Create, fmt.Sprint("team-", i)), i+1)
	}
	first, second, third := t.take(t.server), t.take(t.other), t.take(t.server)
	if fourth := t.take(t.other); first == nil || second == nil || third == nil || fourth != nil || first.UID == second.UID || second.UID == third.UID || first.UID == third.UID {
		t.Fatalf("taken: %+v, %+v, %+v, %+v", first, second, third, fourth)
	}
	if got := t.capacity("round(extract(epoch FROM observation_lease_until - now()))"); got != "60" {
		t.Errorf("a lease of %s seconds", got)
	}
	// The server that has one stops. Another one gets it when the lease ends, and not before.
	t.sql("UPDATE capacity SET observation_lease_until = now() - interval '1 second' WHERE uid = '" + first.UID + "'")
	again := t.take(t.other)
	if again == nil || again.UID != first.UID || again.Number != first.Number+1 {
		t.Fatalf("taken over: %+v", again)
	}
	t.record(again, sight(ready))
	if got := value(t.T, t.admin, "SELECT (observed_at = $2)::text FROM capacity WHERE uid = $1", again.UID, again.Now); got != "true" {
		t.Error("the time is not that of the beginning")
	}
	before := everything(t.T, t.admin)
	// It was only paused: what it read is dropped, also when nobody has the lease any more.
	if err := store.RecordObservation(t.Context(), t.server, first, sight(failed)); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("a late result: %v", err)
	}
	if err := store.RetryObservation(t.Context(), t.server, first, "late"); err != nil {
		t.Error(err)
	}
	if everything(t.T, t.admin) != before {
		t.Error("the late result changed something")
	}
}

func TestWhenObservationsAreDue(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	t.deliver(r, seen(r, 1, capacity.Open, 1))
	t.sql("UPDATE capacity SET next_observation_at = now() + interval '1 minute'")
	if o := t.take(t.server); o != nil {
		t.Fatalf("one that is not due: %+v", o)
	}
	t.decide(0, seen(r, 1, capacity.Merged, 2)) // at once
	o := t.take(t.server)
	if o == nil {
		t.Fatal("a decision does not make it due")
	}
	t.record(o, sight(ready))
	for quiet, want := range map[string]string{"0 seconds": "5", "40 seconds": "5", "3 minutes": "18", "9 minutes": "54", "1 day": "60"} {
		t.sql("UPDATE capacity SET phase_since = now() - interval '" + quiet + "'")
		t.sql("UPDATE request SET updated_at = now() - interval '2 days'")
		if t.observe(ready); t.in() != want {
			t.Errorf("after %s without a change the next one is in %s seconds, want %s", quiet, t.in(), want)
		}
	}
	t.sql("UPDATE capacity SET phase_since = now() - interval '2 days'")
	t.sql("UPDATE request SET updated_at = now() - interval '4 minutes'") // a request counts too
	if t.observe(ready); t.in() != "24" {
		t.Errorf("4 minutes after a request the next one is in %s seconds", t.in())
	}

	// Failures erase nothing, and end with the next success.
	before := t.capacity("phase, reason, observation, observed_at")
	for _, want := range []string{"5", "10", "20", "40", "60", "60"} {
		t.due()
		if err := store.RetryObservation(t.Context(), t.server, t.take(t.server), "unavailable"); err != nil {
			t.Fatal(err)
		}
		if t.in() != want {
			t.Errorf("tried again in %s seconds, want %s", t.in(), want)
		}
	}
	if after := t.capacity("phase, reason, observation, observed_at"); after != before {
		t.Errorf("before the failures %s, after them %s", before, after)
	}
	t.due()
	if o := t.take(t.server); o.Error != "unavailable" {
		t.Errorf("the error is %q", o.Error)
	}
	t.observe(ready)
	if got := t.capacity("observation_failures, observation_error"); got != "0" {
		t.Errorf("after a success: %s", got)
	}
}

func TestDifferencesAreEvents(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	from := len(t.events(r))
	want := func(want ...string) {
		t.Helper()
		all := t.events(r)
		if got := all[from:]; !slices.Equal(got, want) {
			t.Errorf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		from = len(all)
	}
	const from1, by = "capacity.observed provider_observation server S ", "capacity.phase_changed lifecycle server S "
	t.observe(awaiting)
	want(from1+"gitlab ->-", from1+"kubernetes ->-") // the phase is known since the merge
	t.observe(ready)
	want(from1+"gitlab ->-", from1+"kubernetes ->-", by+"kubernetes provisioning>ready", "request.succeeded lifecycle server S a2p merged>succeeded")
	for i := range 20 {
		again := ready
		again.ExecutionMessage = fmt.Sprint("Pipeline ", i) // the newest one
		t.observe(again)
	}
	want()
	degraded := ready
	degraded.Resources = resource(capacity.Matching)
	degraded.Resources[0].Health, degraded.Resources[0].Message = capacity.Broken, strings.Repeat("é", 1001)
	t.observe(degraded)
	want(from1+"kubernetes ->-", by+"kubernetes ready>degraded")
	last := value(t.T, t.admin, "SELECT data::text FROM event WHERE type = 'capacity.observed' ORDER BY id DESC LIMIT 1")
	for _, part := range []string{`"previous_status": "True"`, `"previous_reason": "observed"`, `"reason": "provider_error"`, `"observed_at": "20`} {
		if !strings.Contains(last, part) {
			t.Errorf("no %s in %s", part, last)
		}
	}
	if n := strings.Count(last, "é"); n != 1000 {
		t.Errorf("a message of %d characters", n)
	}
	if n := strings.Count(t.capacity("observation"), "é"); n != 1001 {
		t.Errorf("the agent gets %d characters", n)
	}
	t.observe(drifted)
	want(from1+"kubernetes ->-", by+"kubernetes degraded>drifted")
	if got := value(t.T, t.admin, "SELECT data->'resources' #>> '{}' FROM event WHERE type = 'capacity.observed' ORDER BY id DESC LIMIT 1"); got != `[{"kind": "Namespace", "name": "x", "state": "absent", "previous_state": "matching"}]` {
		t.Errorf("resources: %s", got)
	}
	// The same status for another reason is a difference too.
	t.observe(failed)
	t.observe(awaiting)
	if got := value(t.T, t.admin, `SELECT string_agg(concat_ws(' ', c->>'type', c->>'previous_status', c->>'status', c->>'reason'), ', ')
		FROM event, jsonb_array_elements(data->'conditions') c
		WHERE id = (SELECT max(id) FROM event WHERE type = 'capacity.observed' AND source = 'gitlab')`); got != "Applied False False awaiting_execution" {
		t.Errorf("conditions: %s", got)
	}
	t.observe(drifted)
	from = len(t.events(r))
	// Nobody asked for what the owner wrote on main.
	byHand := sight(drifted)
	byHand.ByHand, byHand.Commit = true, "c2"
	t.due()
	t.record(t.take(t.server), byHand)
	want()
	if got := value(t.T, t.admin, "SELECT concat_ws(' ', category, actor_type, source, previous_state, new_state, capacity_uid = $1, request_id) FROM event WHERE type = 'desired_state.changed'", r.CapacityUID); got != "gitlab_observation server gitlab c1 c2 t" {
		t.Errorf("changed by hand: %s", got)
	}
}

// What an observation says of the latest merged request, whatever was said before.
func TestConclusions(t0 *testing.T) {
	t := newRequestTest(t0)
	for i, tt := range []struct {
		action string
		seen   []capacity.Facts
		want   string
	}{
		{capacity.Create, []capacity.Facts{awaiting}, "merged"},
		{capacity.Create, []capacity.Facts{ready}, "succeeded 12 https://gitlab.example/12"},
		{capacity.Create, []capacity.Facts{ready, failed}, "succeeded 12 https://gitlab.example/12"},
		{capacity.Create, []capacity.Facts{failed}, "failed execution_failed 12 https://gitlab.example/12"},
		{capacity.Create, []capacity.Facts{failed, awaiting}, "failed execution_failed 12 https://gitlab.example/12"},
		{capacity.Create, []capacity.Facts{failed, awaiting, ready}, "succeeded 12 https://gitlab.example/12"},
		{capacity.Create, []capacity.Facts{released}, "merged"}, // taken off main by hand
		{capacity.Change, []capacity.Facts{drifted}, "merged"},
		{capacity.Change, []capacity.Facts{ready}, "succeeded 12 https://gitlab.example/12"},
		{capacity.Release, []capacity.Facts{ready}, "merged"}, // put back by hand
		{capacity.Release, []capacity.Facts{removing}, "merged"},
		{capacity.Release, []capacity.Facts{removing, released}, "succeeded 12 https://gitlab.example/12"},
	} {
		name := fmt.Sprint("team-", i)
		r := t.merged(t.ask(t.alice, capacity.Create, name), 2*i)
		if tt.action != capacity.Create {
			t.sql("UPDATE request SET status = 'succeeded'")
			r = t.merged(t.ask(t.alice, tt.action, name), 2*i+1)
		}
		for _, f := range tt.seen {
			t.observe(f)
		}
		if got := value(t.T, t.admin, "SELECT concat_ws(' ', status, reason, pipeline_id, pipeline_url) FROM request WHERE id = $1", r.ID); got != tt.want {
			t.Errorf("%s, case %d: %q, want %q", tt.action, i, got, tt.want)
		}
		t.sql("UPDATE capacity SET ended_at = now(), next_observation_at = NULL")
	}
}

// The execution that failed did not do what somebody finished by hand, so the request does not keep it.
func TestDoneWithoutAnExecution(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 0)
	ran := func() string {
		return value(t.T, t.admin, "SELECT concat_ws(' ', status, run_id, run_url, run_revision) FROM request WHERE id = $1", r.ID)
	}
	t.observe(failed)
	if got := ran(); got != "failed 12 https://gitlab.example/12 c12" {
		t.Fatalf("it is %s", got)
	}
	t.due()
	s := sight(ready)
	s.Run = store.Run{}
	t.record(t.take(t.server), s)
	if got := ran(); got != "succeeded" {
		t.Errorf("it is %s", got)
	}
}

// What was read before a request changed says nothing of what it is now.
func TestChangedDuringTheObservation(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	r = t.deliver(r, seen(r, 1, capacity.Open, 1))
	dropped := func(meanwhile func()) {
		t.Helper()
		t.due()
		o := t.take(t.server)
		meanwhile()
		before := t.capacity("phase, observation") + value(t.T, t.admin, "SELECT count(*)::text FROM event")
		t.record(o, sight(released))
		if after := t.capacity("phase, observation") + value(t.T, t.admin, "SELECT count(*)::text FROM event"); after != before {
			t.Errorf("before %s, after %s", before, after)
		}
		if got := t.capacity("ended_at IS NULL, next_observation_at <= now(), observation_lease_until"); got != "t t" {
			t.Errorf("living, due, leased: %s", got)
		}
	}
	dropped(func() { t.decide(0, seen(r, 1, capacity.Merged, 2)) })
	t.wantState(r, "merged living")
	dropped(func() { t.accept(t.ask(t.alice, capacity.Release, "team-a")) })
	t.sql("UPDATE request SET status = 'superseded' WHERE status = 'queued'")
	// It is rejected meanwhile: it ended, and is not observed any more.
	t.sql("UPDATE request SET status = 'submitted', gitlab_updated_at = NULL WHERE id = '" + r.ID + "'")
	t.due()
	o := t.take(t.server)
	t.decide(0, seen(r, 1, capacity.Closed, 9))
	if err := store.RecordObservation(t.Context(), t.server, o, sight(awaiting)); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("recorded after the end: %v", err)
	}
	if got := t.capacity("phase, reason, ended_at IS NULL, next_observation_at"); got != "rejected closed_without_merge f" {
		t.Errorf("rejected meanwhile: %s", got)
	}

	// Another agent got the name meanwhile, which changes no request of the first one.
	taken := t.merged(t.ask(t.alice, capacity.Create, "team-b"), 5)
	t.sql("UPDATE capacity SET next_observation_at = NULL WHERE uid <> '" + taken.CapacityUID + "'")
	o = t.take(t.server)
	t.accept(t.ask(t.bob, capacity.Create, "team-b"))
	if err := store.RecordObservation(t.Context(), t.server, o, sight(ready)); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("recorded after it was given away: %v", err)
	}
	phase := func() string {
		return value(t.T, t.admin, "SELECT concat_ws(' ', phase, ended_at IS NULL) FROM capacity WHERE uid = $1", taken.CapacityUID)
	}
	if got := phase(); got != "released f" {
		t.Errorf("given away meanwhile: %s", got)
	}
	// And back, while a server says how it ended. Bob's own is due at the same instant.
	t.sql("UPDATE capacity SET next_observation_at = NULL WHERE uid <> '" + taken.CapacityUID + "'")
	if o = t.take(t.server); o == nil || o.UID != taken.CapacityUID {
		t.Fatalf("taken: %+v", o)
	}
	t.sql("UPDATE capacity SET ended_at = now() WHERE ended_at IS NULL AND name = 'team-b'")
	t.sql("UPDATE capacity SET ended_at = NULL, phase = 'provisioning' WHERE uid = '" + taken.CapacityUID + "'")
	t.record(o, sight(released))
	if got := phase(); got != "provisioning t" {
		t.Errorf("given back meanwhile: %s", got)
	}
}

func TestEndOfACapacity(t0 *testing.T) {
	t := newRequestTest(t0)
	created := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.observe(ready)
	release := t.accept(t.ask(t.alice, capacity.Release, "team-a"))
	release = t.deliver(release, seen(release, 2, capacity.Open, 1))
	// It was merged and executed, and nobody has recorded the merge.
	unrecorded := sight(released)
	unrecorded.Unrecorded = true
	t.due()
	t.record(t.take(t.server), unrecorded)
	t.wantState(release, "submitted living")
	if got := t.capacity("phase"); got != "released" {
		t.Errorf("the phase is %s", got)
	}
	t.decide(0, seen(release, 2, capacity.Merged, 3))
	t.observe(released)
	t.wantState(release, "succeeded ended")
	t.wantState(created, "succeeded ended")
	if got := t.events(release); got[len(got)-1] != "capacity.ended lifecycle server S a2p living>ended" {
		t.Errorf("events: %v", got)
	}
	if got := t.capacity("phase, reason, next_observation_at, observation_lease_until"); got != "released resources_gone" {
		t.Errorf("ended: %s", got)
	}

	// Another agent asks for a name before an observation has seen that it is free.
	t.merged(t.ask(t.alice, capacity.Create, "team-b"), 3)
	t.observe(ready)
	release = t.merged(t.ask(t.alice, capacity.Release, "team-b"), 4)
	t.accept(t.ask(t.bob, capacity.Create, "team-b"))
	t.wantState(release, "merged ended")
	t.sql("UPDATE capacity SET next_observation_at = NULL WHERE ended_at IS NULL")
	o := t.take(t.server)
	if o == nil || o.AgentID != t.alice.ID || o.EndedAt == nil {
		t.Fatalf("due: %+v", o)
	}
	t.record(o, sight(released))
	t.wantState(release, "succeeded ended")
	if again := t.take(t.server); again != nil {
		t.Errorf("observed once more: %+v", again)
	}
}

// Unrecorded evidence can be that of the next request.
func TestUnrecordedMergeConcludesNothing(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	for _, f := range []capacity.Facts{failed, released} {
		t.due()
		s := sight(f)
		s.Unrecorded = true
		t.record(t.take(t.server), s)
		t.wantState(r, "merged living")
	}
}

// A server that stood still says nothing about now, also when no other one took the Capacity.
func TestAfterTheLease(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.due()
	o := t.take(t.server)
	t.sql("UPDATE capacity SET observation_lease_until = now() - interval '1 second'")
	before := t.capacity("observation, phase, observation_failures, next_observation_at")
	if err := store.RecordObservation(t.Context(), t.server, o, sight(ready)); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("recorded: %v", err)
	}
	if err := store.RetryObservation(t.Context(), t.server, o, "upstream_refused"); err != nil {
		t.Error(err)
	}
	if after := t.capacity("observation, phase, observation_failures, next_observation_at"); after != before {
		t.Errorf("before %s, after %s", before, after)
	}
	t.wantState(r, "merged living")
	t.observe(ready)
	t.wantState(r, "succeeded living")
}

func TestStale(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		age          time.Duration
		ended, never bool
		want         bool
	}{
		{3 * time.Minute, false, false, false}, {3*time.Minute + time.Second, false, false, true},
		{time.Hour, true, false, false}, {time.Hour, false, true, false},
	} {
		o := &store.Observed{Now: now, ObservedAt: now.Add(-tt.age), Seen: &store.Observation{}}
		if tt.ended {
			o.EndedAt = &now
		}
		if tt.never {
			o.Seen = nil
		}
		if o.Stale() != tt.want {
			t.Errorf("%+v: %v", tt, o.Stale())
		}
	}
}

// A Capacity that the server's role has spoilt does not keep the others from being observed.
func TestSpoiltCapacityStopsNoOther(t0 *testing.T) {
	t := newRequestTest(t0)
	spoilt, other := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1), t.merged(t.ask(t.alice, capacity.Create, "team-b"), 2)
	if _, err := t.server.Exec(t.Context(), "UPDATE capacity SET observation_number = 1000000000000, observation_failures = 1000000000, next_observation_at = '2020-01-01' WHERE uid = $1", spoilt.CapacityUID); err != nil {
		t.Fatal(err)
	}
	if o := t.take(t.server); o == nil || o.UID != other.CapacityUID {
		t.Errorf("taken: %+v", o)
	}
}
