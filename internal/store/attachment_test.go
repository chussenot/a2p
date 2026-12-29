package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

// of is a request with a new key for a Capacity of a kind, that saw what the database says
// now and that the name is free.
func (t *requestTest) of(agent *store.Agent, action, kind, name string, p capacity.Parameters) store.Acceptance {
	t.Helper()
	a := t.ask(agent, action, name)
	seen, err := store.LatestRequest(t.Context(), t.server, kind, name)
	if err != nil {
		t.Fatal(err)
	}
	a.Kind, a.Seen, a.Fingerprint, a.Parameters = kind, seen, sum(action+kind+name), nil
	if action == capacity.Release {
		return a
	}
	a.Parameters, a.Named = p, map[string]string{}
	for _, reference := range capacity.Lookup(kind).References(p) { // as the server found it
		if reference.Kind == nil {
			continue
		}
		if named, err := store.LatestRequest(t.Context(), t.server, reference.Kind.Name, reference.Name); err != nil {
			t.Fatal(err)
		} else if named != nil {
			a.Named[reference.Parameter] = named.CapacityUID
		}
	}
	return a
}

// attach is the creation of an attachment of an agent to redis.<service>, into a namespace.
func (t *requestTest) attach(agent *store.Agent, name, service, namespace, alias string) store.Acceptance {
	t.Helper()
	return t.of(agent, capacity.Create, "attachment", name,
		capacity.Parameters{"service": "redis." + service, "namespace": namespace, "alias": alias, "rotation": 1})
}

// has makes a merged Capacity of an agent: merged before anything else of the test is decided.
func (t *requestTest) has(agent *store.Agent, kind, name string) *store.Request {
	t.Helper()
	r := t.accept(t.of(agent, capacity.Create, kind, name, capacity.Parameters{"plan": "small"}))
	return t.deliver(r, seen(r, 100+t.keys, capacity.Merged, 0))
}

// refusedAt wants a refusal that rests on the registry alone: of a parameter, or because of
// these Capacities. Nothing is recorded.
func (t *requestTest) refusedAt(a store.Acceptance, reason, parameter string, users ...string) {
	t.Helper()
	before := everything(t.T, t.admin)
	_, accepted, err := store.Accept(t.Context(), t.server, a)
	r, ok := errors.AsType[*store.Refused](err)
	if !ok || accepted || r.Reason != reason || r.Parameter != parameter || !slices.Equal(r.Users, users) || len(r.Open) != 0 {
		t.Fatalf("got %+v (%v), want %s at %q because of %v", r, err, reason, parameter, users)
	}
	if everything(t.T, t.admin) != before {
		t.Error("a refusal was recorded")
	}
}

// What an attachment names must be living Capacities of its agent, the service before the
// namespace, and without a release that is open or merged.
func TestReferencesOfAnAttachment(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders")
	t.has(t.alice, "namespace", "team-a")
	t.has(t.bob, "redis", "stock")
	t.has(t.bob, "namespace", "team-b")

	t.refusedAt(t.attach(t.bob, "x", "orders", "team-b", "cache"), store.InvalidParameters, "service")
	t.refusedAt(t.attach(t.bob, "x", "stock", "team-a", "cache"), store.InvalidParameters, "namespace")
	t.refusedAt(t.attach(t.bob, "x", "orders", "team-a", "cache"), store.InvalidParameters, "service") // the first alone
	t.refusedAt(t.attach(t.alice, "x", "nothing", "team-a", "cache"), store.InvalidParameters, "service")
	t.refusedAt(t.attach(t.alice, "x", "orders", "nothing", "cache"), store.InvalidParameters, "namespace")
	// A cache of that name is not the redis.
	t.has(t.alice, "cache", "nothing")
	t.refusedAt(t.attach(t.alice, "x", "nothing", "team-a", "cache"), store.InvalidParameters, "service")

	// A release that is queued, submitted or merged; one that was rejected leaves the service.
	release := t.accept(t.of(t.alice, capacity.Release, "redis", "orders", nil))
	t.refusedAt(t.attach(t.alice, "x", "orders", "team-a", "cache"), store.InvalidParameters, "service")
	release = t.deliver(release, seen(release, 2, capacity.Open, 1))
	t.refusedAt(t.attach(t.alice, "x", "orders", "team-a", "cache"), store.InvalidParameters, "service")
	t.decide(0, seen(release, 2, capacity.Closed, 2))
	t.wantState(release, "rejected living")
	first := t.accept(t.attach(t.alice, "x", "orders", "team-a", "cache"))

	merged := t.merged(t.of(t.bob, capacity.Release, "namespace", "team-b", nil), 3)
	t.wantState(merged, "merged living")
	t.refusedAt(t.attach(t.bob, "y", "stock", "team-b", "cache"), store.InvalidParameters, "namespace")

	// A change of the attachment names what its creation named: nothing is checked again.
	t.deliver(first, seen(first, 4, capacity.Merged, 4))
	t.sql("UPDATE capacity SET ended_at = now() WHERE kind = 'namespace' AND name = 'team-a'")
	rotation := t.of(t.alice, capacity.Change, "attachment", "x", capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 2})
	t.accept(rotation)
}

// One alias in a namespace, among the living attachments of the agent.
func TestOneAliasInANamespace(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders")
	t.has(t.alice, "namespace", "team-a")
	t.has(t.alice, "namespace", "team-b")
	first := t.accept(t.attach(t.alice, "x", "orders", "team-a", "cache"))
	t.refusedAt(t.attach(t.alice, "y", "orders", "team-a", "cache"), store.InvalidParameters, "alias", "attachment.x")
	t.accept(t.attach(t.alice, "y", "orders", "team-b", "cache")) // another namespace
	t.accept(t.attach(t.alice, "z", "orders", "team-a", "other")) // another alias

	// Once the first one never was, its alias is free.
	first = t.deliver(first, seen(first, 2, capacity.Open, 1))
	t.decide(0, seen(first, 2, capacity.Closed, 2))
	t.wantState(first, "rejected ended")
	t.accept(t.attach(t.alice, "w", "orders", "team-a", "cache"))

	// Two at the same time, on two servers: one passes.
	for round := range 10 {
		alias := fmt.Sprint("at-once-", round)
		winners, others := t.together([]store.Acceptance{
			t.attach(t.alice, fmt.Sprint("a", round), "orders", "team-a", alias),
			t.attach(t.alice, fmt.Sprint("b", round), "orders", "team-a", alias),
		})
		if len(winners) != 1 || len(others) != 1 {
			t.Fatalf("%d of two attachments with one alias were accepted", len(winners))
		}
		if r, ok := errors.AsType[*store.Refused](others[0].err); !ok || r.Reason != store.InvalidParameters || r.Parameter != "alias" {
			t.Fatalf("the other one: %v", others[0].err)
		}
		// Its request would count for the limit of open changes.
		t.decide(0, seen(t.deliver(winners[0], seen(winners[0], 10+round, capacity.Open, 1)), 10+round, capacity.Merged, 2))
	}
}

// A release of what a living attachment names is refused, from the acceptance of the
// attachment's creation until its end was observed, on the registry alone.
func TestInUse(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders")
	t.has(t.alice, "redis", "free")
	t.has(t.alice, "namespace", "team-a")
	t.has(t.alice, "cache", "orders") // a name is not an id
	attachment := t.accept(t.attach(t.alice, "x", "orders", "team-a", "cache"))
	second := t.accept(t.attach(t.alice, "a", "orders", "team-a", "other"))

	// Requested, not merged.
	releaseService := t.of(t.alice, capacity.Release, "redis", "orders", nil)
	t.refusedAt(releaseService, store.InUse, "", "attachment.a", "attachment.x")
	t.refusedAt(t.of(t.alice, capacity.Release, "namespace", "team-a", nil), store.InUse, "", "attachment.a", "attachment.x")
	t.accept(t.of(t.alice, capacity.Release, "redis", "free", nil))
	t.accept(t.of(t.alice, capacity.Release, "cache", "orders", nil))
	// A change is not a release.
	t.accept(t.of(t.alice, capacity.Change, "namespace", "team-a", capacity.Parameters{"plan": "medium"}))
	t.sql("UPDATE request SET status = 'rejected' WHERE action = 'change'")
	releaseNamespace := t.of(t.alice, capacity.Release, "namespace", "team-a", nil)

	// The creation of one was rejected: it never was.
	second = t.deliver(second, seen(second, 2, capacity.Open, 1))
	t.decide(0, seen(second, 2, capacity.Closed, 2))
	t.refusedAt(releaseService, store.InUse, "", "attachment.x")

	// Merged, then rotated: what its creation named still counts.
	t.deliver(attachment, seen(attachment, 3, capacity.Merged, 3))
	t.merged(t.of(t.alice, capacity.Change, "attachment", "x", capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 2}), 4)
	t.refusedAt(releaseService, store.InUse, "", "attachment.x")
	// After an import the registry can lack its creation: the first request that it has decides.
	t.sql("UPDATE request r SET action = 'change' FROM capacity c WHERE c.uid = r.capacity_uid AND c.kind = 'attachment' AND c.name = 'x' AND r.action = 'create'")
	t.refusedAt(releaseService, store.InUse, "", "attachment.x")

	// Released and executed, and no observation has seen it: still in use. Then it ended.
	release := t.merged(t.of(t.alice, capacity.Release, "attachment", "x", nil), 5)
	t.wantState(release, "merged living")
	t.refusedAt(releaseService, store.InUse, "", "attachment.x")
	t.refusedAt(releaseNamespace, store.InUse, "", "attachment.x")
	t.sql("UPDATE capacity SET ended_at = now(), phase = 'released' WHERE kind = 'attachment' AND name = 'x'")
	t.accept(releaseService)
	t.accept(releaseNamespace)
}

// In the transaction: not_found, name_unavailable and change_in_progress, then in_use, the
// service, the namespace, the alias, and too_many_changes. Each pair in its order.
func TestOrderOfTheRefusalsOfAnAttachment(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders")
	t.has(t.alice, "namespace", "team-a")
	t.has(t.bob, "redis", "stock")
	t.has(t.bob, "namespace", "team-b")
	t.accept(t.attach(t.alice, "x", "orders", "team-a", "cache"))
	taken := t.accept(t.attach(t.bob, "taken", "stock", "team-b", "cache"))
	limit := func(agent *store.Agent, name string, n int) {
		update(t.T, t.admin, name, store.AgentChanges{Policy: &capacity.Policy{MaxOpenChanges: n, Kinds: cpu(700).Kinds}})
		agent.PolicyVersion++
	}
	limit(t.alice, "alice", 1) // alice has one open change, and may have one: every request of hers is one too many

	// not_found before in_use: a release of what another agent's attachment names.
	t.refused(t.of(t.bob, capacity.Release, "redis", "orders", nil), store.NotFound)
	// name_unavailable before the references, the alias and the limit: a name that bob has,
	// for an attachment to what is not alice's, with an alias that she has.
	t.refused(t.attach(t.alice, "taken", "stock", "team-b", "cache"), store.NameUnavailable, taken)
	free := t.attach(t.alice, "y", "stock", "team-b", "cache")
	free.NameIsFree = false
	t.refused(free, store.NameUnavailable)
	// change_in_progress before in_use: a service in use that has an open change.
	change := t.accept2(t.of(t.alice, capacity.Change, "redis", "orders", capacity.Parameters{"plan": "medium"}), t.alice, "alice", limit)
	t.refused(t.of(t.alice, capacity.Release, "redis", "orders", nil), store.ChangeInProgress, change)
	t.sql("UPDATE request SET status = 'rejected' WHERE id = '" + change.ID + "'")
	// in_use before too_many_changes.
	t.refusedAt(t.of(t.alice, capacity.Release, "redis", "orders", nil), store.InUse, "", "attachment.x")
	// The service before the namespace, the namespace before the alias, the alias before too_many_changes.
	t.refusedAt(t.attach(t.alice, "y", "stock", "team-b", "cache"), store.InvalidParameters, "service")
	t.refusedAt(t.attach(t.alice, "y", "orders", "team-b", "cache"), store.InvalidParameters, "namespace")
	t.refusedAt(t.attach(t.alice, "y", "orders", "team-a", "cache"), store.InvalidParameters, "alias", "attachment.x")
	// And the limit last: the open requests of every kind count.
	open, err := store.LatestRequest(t.Context(), t.server, "attachment", "x")
	if err != nil {
		t.Fatal(err)
	}
	t.refused(t.attach(t.alice, "y", "orders", "team-a", "other"), store.TooManyChanges, open)
}

// accept2 accepts a request of an agent that is at its limit of open changes, which is put
// back afterwards.
func (t *requestTest) accept2(a store.Acceptance, agent *store.Agent, name string, limit func(*store.Agent, string, int)) *store.Request {
	t.Helper()
	limit(agent, name, 5)
	a.Agent = agent
	r := t.accept(a)
	limit(agent, name, 1)
	return r
}

// A release of a service and an attachment to it, sent together to two servers: one passes.
func TestReleaseAndAttachmentAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "namespace", "team-a")
	for round := range 20 {
		service := fmt.Sprint("orders-", round)
		t.has(t.alice, "redis", service)
		pair := []store.Acceptance{
			t.of(t.alice, capacity.Release, "redis", service, nil),
			t.attach(t.alice, fmt.Sprint("x", round), service, "team-a", fmt.Sprint("alias-", round)),
		}
		if round%2 == 1 { // each on each server
			slices.Reverse(pair)
		}
		winners, others := t.together(pair)
		if len(winners) != 1 || len(others) != 1 {
			t.Fatalf("round %d: %d of a release and an attachment were accepted", round, len(winners))
		}
		r, ok := errors.AsType[*store.Refused](others[0].err)
		switch {
		case !ok:
			t.Fatalf("round %d: %v", round, others[0].err)
		case winners[0].Action == capacity.Release && (r.Reason != store.InvalidParameters || r.Parameter != "service"):
			t.Fatalf("round %d: the release passed, and the attachment got %+v", round, r)
		case winners[0].Action == capacity.Create && (r.Reason != store.InUse || len(r.Users) != 1):
			t.Fatalf("round %d: the attachment passed, and the release got %+v", round, r)
		}
		t.sql("UPDATE request SET status = 'merged', merge_request = 1 WHERE status = 'queued'") // not to reach the limit
	}
}

// An administrator's release is refused like the agent's, in its place: after an open
// request, which is named first. It takes the lock of the agent.
func TestAdministratorsReleaseInUse(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders")
	t.has(t.alice, "namespace", "team-a")
	attachment := t.accept(t.attach(t.alice, "x", "orders", "team-a", "cache"))
	for _, id := range []string{"redis.orders", "namespace.team-a"} {
		before := everything(t.T, t.admin)
		_, err := store.ReleaseCapacity(t.Context(), t.admin, id)
		if err == nil || !strings.Contains(err.Error(), id+" is in use") || !strings.Contains(err.Error(), "attachment.x") {
			t.Errorf("the release of %s: %v", id, err)
		}
		if everything(t.T, t.admin) != before {
			t.Errorf("the refused release of %s was recorded", id)
		}
	}
	// An open request comes first.
	change := t.accept(t.of(t.alice, capacity.Change, "redis", "orders", capacity.Parameters{"plan": "medium"}))
	if _, err := store.ReleaseCapacity(t.Context(), t.admin, "redis.orders"); err == nil || !strings.Contains(err.Error(), change.ID) || strings.Contains(err.Error(), "in use") {
		t.Errorf("with an open change: %v", err)
	}
	t.sql("UPDATE request SET status = 'rejected' WHERE id = '" + change.ID + "'")

	// While a server's transaction for the agent runs, the administrator waits for its lock.
	tx, err := t.admin.Begin(t.Context()) // not the server's role, which an administrator ends
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", t.alice.ID); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	_, err = store.ReleaseCapacity(short, t.admin, "redis.orders")
	cancel()
	if err == nil || strings.Contains(err.Error(), "in use") {
		t.Errorf("under the lock of the agent: %v", err)
	}
	if err := tx.Rollback(t.Context()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Fatal(err)
	}

	// Once the attachment never was, the release is recorded.
	attachment = t.deliver(attachment, seen(attachment, 2, capacity.Open, 1))
	t.decide(0, seen(attachment, 2, capacity.Closed, 2))
	if _, err := store.ReleaseCapacity(t.Context(), t.admin, "redis.orders"); err != nil {
		t.Errorf("after the attachment: %v", err)
	}
	// And an attachment cannot name what an administrator releases.
	t.refusedAt(t.attach(t.alice, "y", "orders", "team-a", "cache"), store.InvalidParameters, "service")
}

// A server that keeps the lock of an agent, or whoever has its password, does not keep an
// administrator from releasing a Capacity of the agent: its connection is ended.
func TestServerCannotStopAdministratorsRelease(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "namespace", "team-a")
	tx, err := t.server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", t.alice.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := store.ReleaseCapacity(ctx, t.admin, "namespace.team-a"); err != nil {
		t.Errorf("while a server keeps the lock of the agent: %v", err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT 1"); err == nil {
		t.Error("the connection of the server lives on")
	}
	_ = tx.Rollback(t.Context())
}

// The creation of a namespace and that of an access to one of its name, by two agents at the same time: the access
// is refused, or the name is not free.
func TestNamespaceAndAccessAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	t.has(t.alice, "redis", "orders") // the store does not look at the kind of a service
	for round := range 10 {
		name := fmt.Sprint("team-", round)
		t.has(t.alice, "namespace", name)
		access := t.of(t.alice, capacity.Create, "access", fmt.Sprint("x", round),
			capacity.Parameters{"service": "redis.orders", "namespace": name, "service_account": "encoder", "role": "read-only"})
		// Its file was removed by hand, which bob's server has seen, and alice's has not yet.
		taken := t.of(t.bob, capacity.Create, "namespace", name, capacity.Parameters{"plan": "small"})
		taken.NameIsFree = true
		winners, others := t.together([]store.Acceptance{access, taken})
		if len(winners) != 1 || len(others) != 1 {
			t.Fatalf("round %d: %d of a namespace and an access to its name were accepted", round, len(winners))
		}
		r, ok := errors.AsType[*store.Refused](others[0].err)
		if want := map[string]string{"access": store.NameUnavailable, "namespace": store.InvalidParameters}[winners[0].Kind]; !ok || r.Reason != want {
			t.Fatalf("round %d: %s passed, and the other one got %v", round, winners[0].Kind, others[0].err)
		}
		t.sql("UPDATE request SET status = 'merged', merge_request = 1 WHERE status = 'queued'") // not to reach the limit
	}
}
