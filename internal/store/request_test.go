package store_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

const project = 7

// gitlabTime is a time of GitLab, n minutes after another one.
func gitlabTime(n int) time.Time { return time.Date(2026, 12, 1, 10, n, 0, 0, time.UTC) }

func sum(s string) []byte {
	d := sha256.Sum256([]byte(s))
	return d[:]
}

// requestTest is a registry with the agents alice and bob.
type requestTest struct {
	*testing.T
	db            *storetest.Database
	admin         *pgxpool.Pool
	server, other *pgxpool.Pool // two servers
	alice, bob    *store.Agent
	keys          int
}

func newRequestTest(t *testing.T) *requestTest {
	t.Helper()
	db, admin, server := registry(t)
	alice, _ := create(t, admin, "alice")
	bob, _ := create(t, admin, "bob")
	return &requestTest{T: t, db: db, admin: admin, server: server, other: open(t, db.ServerFile), alice: alice, bob: bob}
}

// ask is a request with a new key, that saw what the database says now and that the name is free.
func (t *requestTest) ask(agent *store.Agent, action, name string) store.Acceptance {
	t.Helper()
	t.keys++
	seen, err := store.LatestRequest(t.Context(), t.server, "namespace", name)
	if err != nil {
		t.Fatal(err)
	}
	a := store.Acceptance{
		Agent: agent, Kind: "namespace", Name: name, Action: action, Keys: [][]byte{sum(fmt.Sprint("key", t.keys))}, Fingerprint: sum(action + name),
		CorrelationID: fmt.Sprint("correlation-", t.keys), ProjectID: project, Seen: seen, NameIsFree: true, Module: "terraform", Format: 1, Placement: local,
	}
	if action != capacity.Release {
		a.Parameters = capacity.Parameters{"cpu_millicores": 500, "size": "small"}
	}
	return a
}

func (t *requestTest) accept(a store.Acceptance) *store.Request {
	t.Helper()
	r, accepted, err := store.Accept(t.Context(), t.server, a)
	if err != nil || !accepted {
		t.Fatalf("accepted = %v, %v", accepted, err)
	}
	return r
}

func (t *requestTest) refused(a store.Acceptance, reason string, open ...*store.Request) {
	t.Helper()
	before := everything(t.T, t.admin)
	_, accepted, err := store.Accept(t.Context(), t.server, a)
	r, ok := errors.AsType[*store.Refused](err)
	if !ok || accepted || r.Reason != reason || len(r.Open) != len(open) {
		t.Fatalf("got %v, want %s because of %d", err, reason, len(open))
	}
	for i := range open {
		if r.Open[i].ID != open[i].ID {
			t.Errorf("because of %s, want %s", r.Open[i].ID, open[i].ID)
		}
	}
	if everything(t.T, t.admin) != before {
		t.Error("a refusal was recorded")
	}
}

func (t *requestTest) fails(a store.Acceptance, want error) {
	t.Helper()
	before := everything(t.T, t.admin)
	if _, accepted, err := store.Accept(t.Context(), t.server, a); accepted || !errors.Is(err, want) {
		t.Errorf("accepted = %v, %v, want %v", accepted, err, want)
	}
	if everything(t.T, t.admin) != before {
		t.Error("something was recorded")
	}
}

func seen(r *store.Request, number int, state capacity.ChangeState, minute int) store.MergeRequest {
	m := store.MergeRequest{
		Branch: r.Branch, Number: number, URL: fmt.Sprint("https://gitlab.example/", number), SubmittedAt: gitlabTime(0),
		State: state, UpdatedAt: gitlabTime(minute),
	}
	if state != capacity.Open {
		m.DecidedAt, m.DecidedBy = m.UpdatedAt, "owner"
	}
	if state == capacity.Merged {
		m.MergedSHA = fmt.Sprint("sha-", number)
	}
	return m
}

// decide records decisions as the follower does, and wants this many unsettled ones.
func (t *requestTest) decide(unsettled int, seen ...store.MergeRequest) []store.Unsettled {
	t.Helper()
	left, err := store.RecordDecisions(t.Context(), t.server, project, time.Time{}, seen...)
	if err != nil || len(left) != unsettled {
		t.Fatalf("unsettled %+v, %v, want %d", left, err, unsettled)
	}
	return left
}

func (t *requestTest) deliver(r *store.Request, m store.MergeRequest) *store.Request {
	t.Helper()
	after, err := store.RecordDelivery(t.Context(), t.server, r, m)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

// merged is a request that was accepted, submitted and merged, with this number, in this minute.
func (t *requestTest) merged(a store.Acceptance, number int) *store.Request {
	t.Helper()
	return t.deliver(t.accept(a), seen(&store.Request{}, number, capacity.Merged, number))
}

// state is the state of a request and whether its Capacity lives.
func (t *requestTest) state(r *store.Request) string {
	t.Helper()
	return value(t.T, t.admin, `SELECT r.status || CASE WHEN c.ended_at IS NULL THEN ' living' ELSE ' ended' END
		FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE r.id = $1`, r.ID)
}

func (t *requestTest) wantState(r *store.Request, want string) {
	t.Helper()
	if got := t.state(r); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// events are those of a request, in their order: type, category, actor, source and states.
func (t *requestTest) events(r *store.Request) []string {
	t.Helper()
	return list(t.T, t.admin, `SELECT concat_ws(' ', type, category, actor_type, replace(replace(actor_id, 'a2p_server', 'S'), '`+r.AgentID+`', 'A'), source,
		coalesce(previous_state, '-') || '>' || coalesce(new_state, '-'), error_class) FROM event WHERE request_id = '`+r.ID+`' ORDER BY id`)
}

// nowRequested is what follows of each creation that is accepted.
const nowRequested = "capacity.phase_changed lifecycle server S gitlab ->requested"

func (t *requestTest) wantEvents(r *store.Request, want ...string) {
	t.Helper()
	if got := t.events(r); !slices.Equal(got, want) {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Whatever the event, it names the same agent, Capacity and call.
	if n := value(t.T, t.admin, "SELECT count(*)::text FROM event WHERE request_id = $1 AND (agent_id, capacity_uid, correlation_id, recorded_by) IS DISTINCT FROM ($2, $3, $4, 'a2p_server')",
		r.ID, r.AgentID, r.CapacityUID, r.CorrelationID); n != "0" {
		t.Errorf("%s events name something else", n)
	}
}

// sql changes the database as its owner, for a state that would take time to reach.
func (t *requestTest) sql(statement string) {
	t.Helper()
	storetest.Exec(t.T, t.db.URL, statement)
}

func TestFromIntentToMerge(t0 *testing.T) {
	t := newRequestTest(t0)
	a := t.ask(t.alice, capacity.Create, "team-a")
	r := t.accept(a)
	if r.Status != store.Queued || r.Attempts != 1 || r.AgentID != t.alice.ID || r.ActorID != t.alice.ID || r.ActorType != "agent" || r.PolicyVersion != 1 ||
		r.ProjectID != project || r.Branch != "a2p/namespace/team-a/"+r.ID || !strings.HasPrefix(r.ID, "req-") || !strings.HasPrefix(r.CapacityUID, "cap-") ||
		!maps.Equal(r.Parameters, a.Parameters) || r.PreviousParameters != nil || r.CorrelationID != "correlation-1" {
		t.Errorf("request = %+v", r)
	}
	for range 2 { // the second time records nothing
		if err := store.RecordCommit(t.Context(), t.server, r, "c0"); err != nil {
			t.Fatal(err)
		}
	}
	first := t.deliver(r, seen(r, 3, capacity.Open, 1))
	if first.Status != store.Submitted || first.MergeRequest != 3 || first.CommitSHA != "c0" || !first.SubmittedAt.Equal(gitlabTime(0)) {
		t.Errorf("delivered = %+v", first)
	}
	update(t.T, t.admin, "alice", store.AgentChanges{Policy: cpu(700)})
	merged := seen(r, 3, capacity.Merged, 2)
	merged.URL = "https://gitlab.example/renamed" // the receipt stays as it was
	t.decide(0, merged, merged)
	last, err := store.Replay(t.Context(), t.server, t.alice.ID, a.Keys, a.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if last.Status != store.Merged || last.DecidedBy != "owner" || !last.DecidedAt.Equal(gitlabTime(2)) || last.MergedSHA != "sha-3" ||
		last.MergeRequestURL != first.MergeRequestURL || last.PolicyVersion != 1 {
		t.Errorf("merged = %+v", last)
	}
	t.wantEvents(r,
		"request.accepted intent agent A a2p ->queued",
		nowRequested,
		"request.branch_created gitlab_write server S a2p ->-",
		"request.submitted gitlab_write server S a2p queued>submitted",
		"request.merged gitlab_observation gitlab_user owner gitlab submitted>merged",
		"capacity.phase_changed lifecycle server S gitlab requested>provisioning")
	data := strings.Join(list(t.T, t.admin, "SELECT data::text FROM event WHERE request_id IS NOT NULL ORDER BY id"), "\n")
	for _, want := range []string{`"cpu_millicores": 500`, `"policy_version": 1`, `"commit": "c0"`, `"merge_request": 3`, r.Branch, `"commit": "sha-3"`} {
		if !strings.Contains(data, want) {
			t.Errorf("no %s in %s", want, data)
		}
	}
	all := strings.Join(list(t.T, t.admin, "SELECT to_jsonb(e)::text FROM event e"), "\n")
	for _, secret := range [][]byte{a.Keys[0], a.Fingerprint} {
		if strings.Contains(all, hex.EncodeToString(secret)) {
			t.Error("an event has a digest")
		}
	}
}

func TestReplay(t0 *testing.T) {
	t := newRequestTest(t0)
	a := t.ask(t.alice, capacity.Create, "team-a")
	r := t.accept(a)
	again := func(a store.Acceptance) (*store.Request, error) {
		t.Helper()
		byKey, err := store.Replay(t.Context(), t.server, a.Agent.ID, a.Keys, a.Fingerprint)
		inside, accepted, err2 := store.Accept(t.Context(), t.server, a)
		if accepted || !errors.Is(err2, err) || (byKey == nil) != (inside == nil) || byKey != nil && byKey.ID != inside.ID {
			t.Fatalf("outside %v, %v; inside %v, %v, accepted %v", byKey, err, inside, err2, accepted)
		}
		return byKey, err
	}
	for _, state := range []string{store.Queued, store.Submitted, store.Merged, store.Rejected, store.Succeeded, store.Failed, store.Superseded} {
		t.sql("UPDATE request SET merge_request = 1, status = '" + state + "'")
		if found, err := again(a); err != nil || found.ID != r.ID || found.Status != state {
			t.Errorf("%s: %+v, %v", state, found, err)
		}
	}
	// From before the registry: the digest was made with the name.
	former := a
	former.Keys = [][]byte{sum("another"), a.Keys[0]}
	if found, err := again(former); err != nil || found.ID != r.ID {
		t.Errorf("former digest: %+v, %v", found, err)
	}
	other := a
	other.Fingerprint = sum("another request")
	if _, err := again(other); !errors.Is(err, store.ErrKeyReused) {
		t.Errorf("another request: %v", err)
	}
	// The same key of another agent is another key.
	if found, err := store.Replay(t.Context(), t.server, t.bob.ID, a.Keys, a.Fingerprint); err != nil || found != nil {
		t.Errorf("bob got %+v, %v", found, err)
	}
	of := t.ask(t.bob, capacity.Create, "team-b")
	of.Keys = a.Keys
	t.accept(of)

	// What was not submitted frees the key, for another request too.
	t.sql("UPDATE request SET status = 'not_submitted' WHERE id = '" + r.ID + "'; UPDATE capacity SET ended_at = now() WHERE uid = '" + r.CapacityUID + "'")
	other.Seen = nil
	if again := t.accept(other); again.ID == r.ID {
		t.Error("the request that was not submitted came back")
	}
}

// at runs f in as many goroutines at once.
func at(n int, f func(int)) {
	var all sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		all.Go(func() { <-start; f(i) })
	}
	close(start)
	all.Wait()
}

type outcome struct {
	agent    *store.Agent
	request  *store.Request
	accepted bool
	err      error
}

// together sends the acceptances through two servers at once.
func (t *requestTest) together(all []store.Acceptance) (winners []*store.Request, others []outcome) {
	t.Helper()
	servers := []*pgxpool.Pool{t.server, t.other}
	outcomes := make([]outcome, len(all))
	at(len(all), func(i int) {
		r, accepted, err := store.Accept(t.Context(), servers[i%2], all[i])
		outcomes[i] = outcome{all[i].Agent, r, accepted, err}
	})
	for _, o := range outcomes {
		if o.accepted {
			winners = append(winners, o.request)
		} else {
			others = append(others, o)
		}
	}
	return winners, others
}

func TestTwentyAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	for round := range 10 {
		name := fmt.Sprint("team-", round)
		var all []store.Acceptance
		for i := range 20 {
			all = append(all, t.ask([]*store.Agent{t.alice, t.bob}[i/2%2], capacity.Create, name))
		}
		winners, others := t.together(all)
		if len(winners) != 1 {
			t.Fatalf("%d winners", len(winners))
		}
		for _, o := range others {
			want := store.NameUnavailable
			if o.agent.ID == winners[0].AgentID {
				want = store.ChangeInProgress
			}
			if r, ok := errors.AsType[*store.Refused](o.err); !ok || r.Reason != want || len(r.Open) != 1 || r.Open[0].ID != winners[0].ID {
				t.Errorf("%s: %v, want %s", o.agent.Name, o.err, want)
			}
		}
		// Then a change of the Capacity, by its owner.
		t.deliver(winners[0], seen(winners[0], round+1, capacity.Merged, round))
		owner := map[string]*store.Agent{t.alice.ID: t.alice, t.bob.ID: t.bob}[winners[0].AgentID]
		all = nil
		for range 20 {
			all = append(all, t.ask(owner, capacity.Change, name))
		}
		winners, others = t.together(all)
		if len(winners) != 1 {
			t.Fatalf("%d winners of a change", len(winners))
		}
		for _, o := range others {
			if r, ok := errors.AsType[*store.Refused](o.err); !ok || r.Reason != store.ChangeInProgress || r.Open[0].ID != winners[0].ID {
				t.Errorf("a change: %v", o.err)
			}
		}
		t.deliver(winners[0], seen(winners[0], round+100, capacity.Merged, round+1))
	}
}

func TestSameKeyAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	winners, others := t.together(slices.Repeat([]store.Acceptance{t.ask(t.alice, capacity.Create, "team-a")}, 20))
	if len(winners) != 1 {
		t.Fatalf("%d winners", len(winners))
	}
	for _, o := range others {
		if o.err != nil || o.request.ID != winners[0].ID {
			t.Errorf("%+v, %v", o.request, o.err)
		}
	}
}

func TestLimitAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	open := map[string]bool{}
	for i := range 4 {
		open[t.accept(t.ask(t.alice, capacity.Create, fmt.Sprint("open-", i))).ID] = true
	}
	var all []store.Acceptance
	for i := range 20 {
		all = append(all, t.ask(t.alice, capacity.Create, fmt.Sprint("team-", i)))
	}
	winners, others := t.together(all)
	if len(winners) != 1 {
		t.Fatalf("%d winners", len(winners))
	}
	open[winners[0].ID] = true
	for _, o := range others {
		r, ok := errors.AsType[*store.Refused](o.err)
		if !ok || r.Reason != store.TooManyChanges || len(r.Open) != 5 {
			t.Fatalf("%v", o.err)
		}
		for _, counted := range r.Open {
			if !open[counted.ID] {
				t.Errorf("%s was counted", counted.ID)
			}
		}
	}
}

// The number of Capacities of a kind, which two servers do not exceed together, and which ends nothing.
func TestMostCapacities(t0 *testing.T) {
	t := newRequestTest(t0)
	most := func(n int) {
		t.Helper()
		p := cpu(700)
		limits := p.Kinds["namespace"]
		limits.MaxCapacities = &n
		p.Kinds["namespace"], p.MaxOpenChanges = limits, 100
		update(t.T, t.admin, "alice", store.AgentChanges{Policy: p})
		t.alice.Policy = p
		t.alice.PolicyVersion++
	}
	most(3)
	first := t.merged(t.ask(t.alice, capacity.Create, "one"), 1)
	t.accept(t.ask(t.alice, capacity.Create, "two"))
	t.accept(t.ask(t.bob, capacity.Create, "of-another")) // which does not count
	var all []store.Acceptance
	for i := range 20 {
		all = append(all, t.ask(t.alice, capacity.Create, fmt.Sprint("team-", i)))
	}
	winners, others := t.together(all)
	if len(winners) != 1 {
		t.Fatalf("%d winners", len(winners))
	}
	for _, o := range others {
		if r, ok := errors.AsType[*store.Refused](o.err); !ok || r.Reason != store.LimitExceeded {
			t.Fatalf("%v", o.err)
		}
	}
	// A lower one leaves what exists, which can be changed and released.
	most(1)
	t.merged(t.ask(t.alice, capacity.Change, "one"), 2)
	t.refused(t.ask(t.alice, capacity.Create, "four"), store.LimitExceeded)
	t.merged(t.ask(t.alice, capacity.Release, "one"), 3)
	most(3)
	t.refused(t.ask(t.alice, capacity.Create, "four"), store.LimitExceeded) // its release has not ended
	t.sql("UPDATE capacity SET ended_at = now() WHERE uid = '" + first.CapacityUID + "'")
	t.accept(t.ask(t.alice, capacity.Create, "four"))
}

// The indexes hold the rules, also against a server that does not check.
func TestIndexes(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	for constraint, sql := range map[string]string{
		"capacity_living": "INSERT INTO capacity (uid, kind, name, agent_id) VALUES ('cap-x', 'namespace', 'team-a', $1)",
		"request_open": `INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch)
			SELECT 'req-x', capacity_uid, $1, $1, 'release', 'queued', 'x' FROM request`,
		"request_key": `INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch, key_digest)
			SELECT 'req-x', capacity_uid, $1, $1, 'release', 'merged', 'x', key_digest FROM request`,
	} {
		if _, err := t.server.Exec(t.Context(), sql, t.alice.ID); err == nil || !strings.Contains(err.Error(), `"`+constraint+`"`) {
			t.Errorf("%s: %v", constraint, err)
		}
	}
	// Nor can a request be for a Capacity of another agent.
	if _, err := t.server.Exec(t.Context(), `INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch)
		VALUES ('req-x', $1, $2, $2, 'release', 'merged', 'x')`, r.CapacityUID, t.bob.ID); err == nil || !strings.Contains(err.Error(), "request_capacity_uid_agent_id_fkey") {
		t.Errorf("a request for another's Capacity: %v", err)
	}
}

func TestRefusals(t0 *testing.T) {
	t := newRequestTest(t0)
	// Nothing there.
	t.refused(t.ask(t.alice, capacity.Change, "team-a"), store.NotFound)
	t.refused(t.ask(t.alice, capacity.Release, "team-a"), store.NotFound)
	a := t.ask(t.alice, capacity.Create, "team-a")
	a.NameIsFree = false
	t.refused(a, store.NameUnavailable)

	// A creation that is open.
	before := t.ask(t.bob, capacity.Create, "team-a") // it read before
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	t.refused(before, store.NameUnavailable, r)
	t.refused(t.ask(t.bob, capacity.Create, "team-a"), store.NameUnavailable, r)
	t.refused(t.ask(t.alice, capacity.Create, "team-a"), store.ChangeInProgress, r)
	t.refused(t.ask(t.alice, capacity.Release, "team-a"), store.ChangeInProgress, r)
	for _, action := range []string{capacity.Change, capacity.Release} { // as if there were nothing
		t.refused(t.ask(t.bob, action, "team-a"), store.NotFound)
	}

	// Merged. A name in use is refused by what was read of it.
	t.deliver(r, seen(r, 1, capacity.Merged, 1))
	t.fails(before, store.ErrReadAgain)
	a = t.ask(t.bob, capacity.Create, "team-a")
	a.NameIsFree = false
	t.refused(a, store.NameUnavailable)
	t.refused(t.ask(t.bob, capacity.Release, "team-a"), store.NotFound)

	// A release that is open.
	release := t.accept(t.ask(t.alice, capacity.Release, "team-a"))
	t.refused(t.ask(t.alice, capacity.Change, "team-a"), store.ChangeInProgress, release)
	t.refused(t.ask(t.alice, capacity.Create, "team-a"), store.NameUnavailable, release)

	// The limit, to which an administrator's release does not count.
	update(t.T, t.admin, "alice", store.AgentChanges{Policy: &capacity.Policy{MaxOpenChanges: 1, Kinds: cpu(700).Kinds}})
	t.alice.PolicyVersion++
	t.refused(t.ask(t.alice, capacity.Create, "team-b"), store.TooManyChanges, release)
	t.sql("UPDATE request SET actor_type = 'administrator' WHERE id = '" + release.ID + "'")
	t.accept(t.ask(t.alice, capacity.Create, "team-b"))
}

// What was checked before the transaction counts only if it is still so.
func TestChangedMeanwhile(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	early := t.ask(t.bob, capacity.Create, "team-a") // read while it was open
	t.deliver(r, seen(r, 1, capacity.Merged, 1))
	t.fails(early, store.ErrReadAgain)
	t.wantState(r, "merged living")

	change := t.ask(t.alice, capacity.Change, "team-a")
	t.merged(t.ask(t.alice, capacity.Change, "team-a"), 2)
	t.fails(change, store.ErrReadAgain)

	// Its creation was rejected: the Capacity ended.
	c := t.accept(t.ask(t.alice, capacity.Create, "team-c"))
	change, early = t.ask(t.alice, capacity.Release, "team-c"), t.ask(t.bob, capacity.Create, "team-c")
	t.deliver(c, seen(c, 3, capacity.Closed, 1))
	t.fails(change, store.ErrReadAgain)
	t.fails(early, store.ErrReadAgain)
	t.accept(t.ask(t.bob, capacity.Create, "team-c"))

	a := t.ask(t.alice, capacity.Create, "team-d")
	update(t.T, t.admin, "alice", store.AgentChanges{Policy: cpu(700)})
	t.fails(a, store.ErrAgentChanged)
	t.alice.PolicyVersion++
	a = t.ask(t.alice, capacity.Create, "team-d")
	setStatus(t.T, t.admin, "alice", store.Suspended)
	t.fails(a, store.ErrAgentChanged)
	setStatus(t.T, t.admin, "alice", store.Active)
	t.accept(a)
}

// waits runs f while another transaction, which did sql, is open, and wants f to end only after it.
func (t *requestTest) waits(what, sql string, f func() error) error {
	t.Helper()
	tx, err := t.other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		t.Errorf("%s did not wait: %v", what, err)
		return err
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	return <-done
}

func TestWaiting(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	// A successor takes the lease while the former attempt writes.
	if err := t.waits("a write during a lease", "UPDATE request SET attempts = attempts + 1", func() error {
		return store.RecordCommit(t.Context(), t.server, r, "late")
	}); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("overwrote its successor: %v", err)
	}
	t.leaseEnds()
	if err := pgx.BeginFunc(t.Context(), t.server, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "SELECT FROM request FOR UPDATE"); err != nil {
			return err
		}
		second, err := store.Lease(t.Context(), t.other, project, "", ways)
		if second != nil {
			t.Errorf("leased what another one is taking: %+v", second)
		}
		return err
	}); err != nil {
		t.Error(err)
	}

	// A decision is recorded while another agent asks for the name, and the reverse.
	ask := t.ask(t.bob, capacity.Create, "team-a")
	if err := t.waits("an acceptance during a decision", "UPDATE capacity SET ended_at = NULL; UPDATE request SET status = 'merged'", func() error {
		_, _, err := store.Accept(t.Context(), t.server, ask)
		return err
	}); !errors.Is(err, store.ErrReadAgain) {
		t.Errorf("bob's request: %v", err)
	}
	if err := t.waits("a decision during an acceptance", "SELECT FROM capacity FOR NO KEY UPDATE", func() error {
		_, err := store.RecordDecisions(t.Context(), t.server, project, time.Time{}, seen(r, 1, capacity.Merged, 1))
		return err
	}); err != nil {
		t.Error(err)
	}
}

func TestOwnership(t0 *testing.T) {
	t := newRequestTest(t0)
	own := func(agent *store.Agent, name string) *store.Request {
		t.Helper()
		o, err := store.OwnCapacity(t.Context(), t.server, agent.ID, "namespace", name)
		if err != nil {
			t.Fatal(err)
		}
		if o == nil {
			return nil
		}
		return o.Latest()
	}
	created := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	if r := own(t.alice, "team-a"); r == nil || r.ID != created.ID || r.EndedAt != nil {
		t.Errorf("alice sees %+v", r)
	}
	if other, none := own(t.bob, "team-a"), own(t.bob, "team-x"); other != nil || none != nil {
		t.Errorf("bob sees %+v, %+v", other, none)
	}

	// Renamed, and another agent takes the name.
	update(t.T, t.admin, "alice", store.AgentChanges{Name: text("alicia")})
	other, _, err := store.CreateAgent(t.Context(), t.admin, store.Agent{Name: "alice", Owner: "Team B", Profile: "https://other.example/", Policy: cpu(1000)})
	if err != nil {
		t.Fatal(err)
	}
	if r := own(t.alice, "team-a"); r == nil || r.AgentName != "alicia" {
		t.Errorf("alicia sees %+v", r)
	}
	if r := own(other, "team-a"); r != nil {
		t.Errorf("the new alice sees %+v", r)
	}
	t.refused(t.ask(other, capacity.Release, "team-a"), store.NotFound)

	// Released, then the name is used again: each sees its own.
	released := t.merged(t.ask(t.alice, capacity.Release, "team-a"), 2)
	t.wantState(released, "merged living") // until its resources are gone
	living := func(agent *store.Agent) (ids string) {
		t.Helper()
		found, err := store.LivingCapacities(t.Context(), t.server, agent.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range found {
			ids += r.Latest().ID + " "
		}
		return ids
	}
	if a, b := living(t.alice), living(t.bob); a != released.ID+" " || b != "" { // the latest of two
		t.Errorf("living: alice has %q, bob %q", a, b)
	}
	mine := t.merged(t.ask(t.bob, capacity.Create, "team-a"), 3)
	if mine.CapacityUID == created.CapacityUID {
		t.Error("the second owner has the first one's Capacity")
	}
	if a, b := living(t.alice), living(t.bob); a != "" || b != mine.ID+" " {
		t.Errorf("living: alice has %q, bob %q", a, b)
	}
	if r := own(t.alice, "team-a"); r == nil || r.ID != released.ID || r.EndedAt == nil {
		t.Errorf("the former owner sees %+v", r)
	}
	if r := own(t.bob, "team-a"); r == nil || r.ID != mine.ID || r.EndedAt != nil {
		t.Errorf("the owner sees %+v", r)
	}
	t.wantEvents(released,
		"request.accepted intent agent A a2p ->queued",
		"request.submitted gitlab_write server S a2p queued>submitted",
		"request.merged gitlab_observation gitlab_user owner gitlab submitted>merged",
		"capacity.phase_changed lifecycle server S gitlab provisioning>releasing",
		"capacity.phase_changed lifecycle server S gitlab releasing>released",
		"capacity.ended lifecycle server S a2p living>ended")

	// Taken off main by hand: there is no release, only what was read.
	t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	t.wantState(mine, "merged ended")
	// Of her two, the one that lives, although its merge has an earlier time.
	second := own(t.alice, "team-a")
	t.deliver(second, seen(second, 4, capacity.Merged, 1))
	if r := own(t.alice, "team-a"); r.ID != second.ID || r.EndedAt != nil {
		t.Errorf("of two: %+v", r)
	}

	// Never submitted: as if it had never been asked for.
	never := t.accept(t.ask(t.bob, capacity.Create, "team-n"))
	if r := own(t.bob, "team-n"); r == nil || r.ID != never.ID {
		t.Errorf("queued: %+v", r)
	}
	if err := store.GiveUp(t.Context(), t.server, never, "main_changed"); err != nil {
		t.Fatal(err)
	}
	if r := own(t.bob, "team-n"); r != nil {
		t.Errorf("not submitted: %+v", r)
	}
}

// The login becomes the author of a commit and the address of one.
func TestReleaseByALoginThatCannotSign(t0 *testing.T) {
	t := newRequestTest(t0)
	t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	login, password := t.db.AdminName+" jr", "x"
	storetest.Exec(t.T, t.db.URL, `CREATE ROLE "`+login+`" LOGIN PASSWORD '`+password+`' IN ROLE a2p_admin`)
	t.Cleanup(func() { storetest.Exec(t.T, t.db.URL, `DROP ROLE "`+login+`"`) })
	admin := openAdmin(t.T, t.db.File(t.T, login, password))
	if _, err := store.ReleaseCapacity(t.Context(), admin, "namespace.team-a"); err == nil || !strings.Contains(err.Error(), "cannot be the author") {
		t.Errorf("released: %v", err)
	}
	if n := value(t.T, t.admin, "SELECT count(*)::text FROM request"); n != "1" {
		t.Errorf("%s requests", n)
	}
}
