package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

func (t *requestTest) lease(server *pgxpool.Pool, projectID int64, id string) *store.Request {
	t.Helper()
	r, err := store.Lease(t.Context(), server, projectID, id, ways)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// leaseEnds makes the leases of now end, and what is to be tried later due.
func (t *requestTest) leaseEnds() {
	t.sql("UPDATE request SET lease_until = now() - interval '1 second' WHERE lease_until IS NOT NULL")
	t.sql("UPDATE request SET next_attempt_at = now() - interval '1 second' WHERE next_attempt_at IS NOT NULL")
}

func TestLease(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	if got := value(t.T, t.admin, "SELECT (lease_until - created_at BETWEEN '59 s' AND '61 s')::text FROM request"); got != "true" {
		t.Error("the lease of an acceptance is not of 60 seconds")
	}
	for _, id := range []string{"", r.ID} {
		if taken := t.lease(t.other, project, id); taken != nil {
			t.Errorf("taken from who recorded it: %+v", taken)
		}
	}
	t.leaseEnds()
	if taken := t.lease(t.other, 8, ""); taken != nil {
		t.Errorf("a server of another project took %+v", taken)
	}
	if taken := t.lease(t.other, 8, r.ID); taken != nil {
		t.Errorf("a server of another project took it by its id: %+v", taken)
	}

	// Of many attempts at once, one has it.
	taken := make([]*store.Request, 20)
	at(20, func(i int) {
		var err error
		if taken[i], err = store.Lease(t.Context(), []*pgxpool.Pool{t.server, t.other}[i%2], project, "", ways); err != nil {
			t.Error(err)
		}
	})
	var second *store.Request
	for _, one := range taken {
		if one != nil && second != nil {
			t.Fatal("two attempts have the same lease")
		}
		if one != nil {
			second = one
		}
	}
	if second == nil || second.ID != r.ID || second.Attempts != 2 || second.AgentName != "alice" || second.AgentStatus != store.Active || second.Kind != "namespace" ||
		string(second.KeyDigest) != string(sum("key1")) {
		t.Fatalf("leased = %+v", second)
	}
	if got := value(t.T, t.admin, "SELECT (lease_until - updated_at)::text FROM request"); got != "00:01:00" {
		t.Errorf("leased for %s", got)
	}

	// The first one was paused. Whatever it does now, the successor's row stays.
	before := everything(t.T, t.admin)
	for name, err := range map[string]error{
		"commit": store.RecordCommit(t.Context(), t.server, r, "late"),
		"later":  store.RetryLater(t.Context(), t.server, r, "late", true),
		"end":    store.GiveUp(t.Context(), t.server, r, "late"),
		"merge request": func() error {
			_, err := store.RecordDelivery(t.Context(), t.server, r, seen(r, 9, capacity.Open, 1))
			return err
		}(),
	} {
		if !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after := everything(t.T, t.admin); after != before {
		t.Errorf("a former attempt changed something:\n%s\nbefore:\n%s", after, before)
	}
	if err := store.RecordCommit(t.Context(), t.other, second, "c0"); err != nil {
		t.Error(err)
	}

	// An administrator's request has no project: the server that takes it gives its own.
	t.sql("UPDATE request SET project_id = NULL, lease_until = NULL")
	if third := t.lease(t.other, 8, ""); third == nil || third.ProjectID != 8 || third.Attempts != 3 {
		t.Errorf("without a project: %+v", third)
	}
}

func TestRetryLater(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	wait := func() string {
		return value(t.T, t.admin, "SELECT extract(epoch FROM next_attempt_at - updated_at)::integer::text FROM request WHERE lease_until IS NULL AND id = $1", r.ID)
	}
	fail := func(class string, refused bool) {
		t.Helper()
		if err := store.RetryLater(t.Context(), t.server, r, class, refused); err != nil {
			t.Fatal(err)
		}
	}
	// An hour without GitLab.
	for attempt := range 60 {
		fail("unavailable", false)
		want := "60"
		if attempt < 4 {
			want = []string{"5", "10", "20", "40"}[attempt]
		}
		if got := wait(); got != want {
			t.Errorf("after attempt %d: %s seconds, want %s", attempt+1, got, want)
		}
		if taken := t.lease(t.server, project, ""); taken != nil {
			t.Fatal("taken before its time")
		}
		if attempt%2 == 0 { // an agent that repeats its request does not wait
			t.leaseEnds()
		}
		if r = t.lease(t.server, project, r.ID); r == nil {
			t.Fatal("not taken by its id")
		}
	}
	failed := "request.delivery_failed gitlab_write server S a2p ->- "
	t.wantEvents(r, "request.accepted intent agent A a2p ->queued", nowRequested, failed+"unavailable")

	since := make([]string, 2)
	for i := range since {
		fail("refused", true)
		r = t.lease(t.server, project, r.ID)
		since[i] = r.RefusedSince.String()
	}
	t.wantEvents(r, "request.accepted intent agent A a2p ->queued", nowRequested, failed+"unavailable", failed+"refused")
	if r.Refusals != 2 || r.LastError != "refused" || since[0] != since[1] {
		t.Errorf("refusals = %d since %v, last %q", r.Refusals, r.RefusedSince, r.LastError)
	}

	if submitted := t.deliver(r, seen(r, 1, capacity.Open, 1)); submitted.LastError != "" {
		t.Errorf("submitted, and still %q", submitted.LastError)
	}

	// The one that waits longest is first.
	r = t.accept(t.ask(t.alice, capacity.Create, "team-c"))
	later := t.accept(t.ask(t.alice, capacity.Create, "team-b"))
	t.leaseEnds()
	t.sql("UPDATE request SET next_attempt_at = now() - interval '1 minute', created_at = now() + interval '1 hour' WHERE id = '" + later.ID + "'")
	if first := t.lease(t.server, project, ""); first == nil || first.ID != later.ID {
		t.Errorf("first = %+v", first)
	}
}

func TestGiveUp(t0 *testing.T) {
	t := newRequestTest(t0)
	giveUp := func(r *store.Request) {
		t.Helper()
		if err := store.GiveUp(t.Context(), t.server, r, "main_changed"); err != nil {
			t.Fatal(err)
		}
	}
	a := t.ask(t.alice, capacity.Create, "team-a")
	r := t.accept(a)
	giveUp(r)
	t.wantState(r, "not_submitted ended")
	t.wantEvents(r,
		"request.accepted intent agent A a2p ->queued",
		nowRequested,
		"request.not_submitted lifecycle server S a2p queued>not_submitted",
		"capacity.ended lifecycle server S a2p living>ended")
	if reason := value(t.T, t.admin, "SELECT reason || ' ' || (lease_until IS NULL) FROM request"); reason != "main_changed true" {
		t.Error(reason)
	}
	created := t.accept(a) // the key and the name are free
	t.deliver(created, seen(created, 1, capacity.Merged, 1))
	change := t.accept(t.ask(t.alice, capacity.Change, "team-a"))
	giveUp(change)
	t.wantState(change, "not_submitted living")
	t.accept(t.ask(t.alice, capacity.Release, "team-a"))
}

// Each state, and what each act makes of it. An act that has no place in the diagram changes
// nothing.
func TestStates(t0 *testing.T) {
	t := newRequestTest(t0)
	lease := func(r *store.Request) error {
		_, err := store.Lease(t.Context(), t.server, project, r.ID, ways)
		return err
	}
	commit := func(r *store.Request) error { return store.RecordCommit(t.Context(), t.server, r, "c0") }
	later := func(r *store.Request) error { return store.RetryLater(t.Context(), t.server, r, "x", true) }
	giveUp := func(r *store.Request) error { return store.GiveUp(t.Context(), t.server, r, "x") }
	delivered := func(state capacity.ChangeState) func(*store.Request) error {
		return func(r *store.Request) error {
			_, err := store.RecordDelivery(t.Context(), t.server, r, seen(r, 1, state, 5))
			return err
		}
	}
	followed := func(state capacity.ChangeState) func(*store.Request) error {
		return func(r *store.Request) error {
			_, err := store.RecordDecisions(t.Context(), t.server, project, time.Time{}, seen(r, 1, state, 5))
			return err
		}
	}
	onMain := func(r *store.Request) error { // its commit is there, and no merge request
		_, err := store.RecordDecisions(t.Context(), t.server, project, time.Time{}, store.MergeRequest{Branch: r.Branch, State: capacity.Merged, MergedSHA: "sha"})
		return err
	}
	gone := func(r *store.Request) error {
		_, err := store.RecordDecisions(t.Context(), t.server, project, time.Time{}, store.MergeRequest{Branch: r.Branch, State: capacity.Closed, Reason: "merge_request_gone"})
		return err
	}
	acts := []struct {
		name string
		do   func(*store.Request) error
		// The state after it, where it is another one.
		to map[string]string
		// Whether it needs a queued request.
		queued bool
	}{
		{"lease", lease, nil, false},
		{"commit", commit, nil, true},
		{"retry later", later, nil, true},
		{"give up", giveUp, map[string]string{"queued living": "not_submitted ended"}, true},
		{"delivered", delivered(capacity.Open), map[string]string{"queued living": "submitted living", "rejected ended": "submitted living"}, false},
		{"opened", followed(capacity.Open), map[string]string{"queued living": "submitted living", "rejected ended": "submitted living"}, false},
		{"closed", followed(capacity.Closed), map[string]string{"queued living": "rejected ended", "submitted living": "rejected ended"}, false},
		{"merged", followed(capacity.Merged), map[string]string{"queued living": "merged living", "submitted living": "merged living", "rejected ended": "merged living"}, false},
		{"on main", onMain, map[string]string{"queued living": "merged living", "submitted living": "merged living", "rejected ended": "merged living"}, false},
		{"gone", gone, map[string]string{"submitted living": "rejected ended"}, false},
	}
	states := []string{"queued living", "submitted living", "rejected ended", "not_submitted ended", "merged living", "succeeded living", "failed living", "superseded living"}
	for _, act := range acts {
		for i, state := range states {
			name := strings.ReplaceAll(act.name, " ", "-") + fmt.Sprint(i)
			r := t.accept(t.ask(t.alice, capacity.Create, name))
			if status, life, _ := strings.Cut(state, " "); status != store.Queued {
				t.sql("UPDATE request SET status = '" + status + "', merge_request = 1, gitlab_updated_at = '" + gitlabTime(1).Format(time.RFC3339) + "' WHERE id = '" + r.ID + "'")
				if life == "ended" {
					t.sql("UPDATE capacity SET ended_at = now() WHERE uid = '" + r.CapacityUID + "'")
				}
			}
			before := t.events(r)
			err := act.do(r)
			if want := act.queued && i > 0; errors.Is(err, store.ErrLeaseLost) != want || err != nil && !want {
				t.Errorf("%s of what is %s: %v", act.name, state, err)
			}
			want, changes := act.to[state]
			if !changes {
				want = state
			}
			t.wantState(r, want)
			after := t.events(r)
			// What is ended for good and seen open or merged is a conflict.
			conflict := state == "not_submitted ended" && slices.Contains([]string{"delivered", "opened", "merged", "on main"}, act.name)
			said := changes || act.queued && i == 0 || conflict
			if said != (len(after) > len(before)) {
				t.Errorf("%s of what is %s: events %v", act.name, state, after[len(before):])
			}
			// Free the place for the next one.
			t.sql("UPDATE request SET status = 'superseded' WHERE status IN ('queued', 'submitted')")
		}
	}
}

func TestOlderAnswer(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	t.deliver(r, seen(r, 1, capacity.Open, 1))
	// It was closed, opened again and seen open: the server that saw it closed was paused.
	t.decide(0, seen(r, 1, capacity.Open, 5))
	before := everything(t.T, t.admin)
	t.decide(0, seen(r, 1, capacity.Closed, 3))
	t.decide(0, seen(r, 1, capacity.Merged, 3))
	if after := everything(t.T, t.admin); after != before {
		t.Errorf("an older answer changed something:\n%s\nbefore:\n%s", after, before)
	}
	t.decide(0, seen(r, 1, capacity.Closed, 6))
	t.wantState(r, "rejected ended")
	t.decide(0, seen(r, 1, capacity.Open, 5))
	t.wantState(r, "rejected ended")
	t.decide(0, seen(r, 1, capacity.Merged, 7))
	t.decide(0, seen(r, 1, capacity.Closed, 8)) // a second merge request of the branch
	t.wantState(r, "merged living")
}

func TestReopened(t0 *testing.T) {
	t := newRequestTest(t0)
	reject := func(a store.Acceptance, number int) *store.Request {
		t.Helper()
		r := t.accept(a)
		t.decide(0, seen(r, number, capacity.Closed, 1))
		t.sql("UPDATE request SET lease_until = NULL")
		return r
	}
	// Nothing took its place.
	r := reject(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.wantState(r, "rejected ended")
	t.decide(0, seen(r, 1, capacity.Open, 2))
	t.wantState(r, "submitted living")
	if got := value(t.T, t.admin, "SELECT concat(decided_at, decided_by, reason) FROM request"); got != "" {
		t.Errorf("still decided: %s", got)
	}
	t.wantEvents(r,
		"request.accepted intent agent A a2p ->queued",
		nowRequested,
		"request.submitted gitlab_write server S a2p queued>submitted",
		"request.rejected gitlab_observation gitlab_user owner gitlab submitted>rejected",
		"capacity.phase_changed lifecycle server S gitlab requested>rejected",
		"capacity.ended lifecycle server S a2p living>ended",
		"request.reopened gitlab_observation gitlab_user unknown gitlab rejected>submitted",
		"capacity.phase_changed lifecycle server S gitlab rejected>requested",
		"capacity.revived lifecycle server S a2p ended>living")

	// The name was given to another agent.
	r = reject(t.ask(t.alice, capacity.Create, "team-b"), 2)
	taken := t.accept(t.ask(t.bob, capacity.Create, "team-b"))
	left := t.decide(1, seen(r, 2, capacity.Open, 2))
	if !left[0].Known || left[0].Number != 2 {
		t.Errorf("unsettled = %+v", left[0])
	}
	t.decide(0, seen(r, 2, capacity.Open, 2)) // said once
	t.wantState(r, "rejected ended")
	t.wantState(taken, "queued living")
	t.decide(1, seen(r, 2, capacity.Merged, 3))
	t.wantState(r, "merged ended")
	t.wantState(taken, "queued living")
	if events := strings.Join(t.events(r), "\n"); strings.Count(events, "request.conflict gitlab_observation server S gitlab ->-") != 2 ||
		!strings.HasSuffix(events, "request.merged gitlab_observation gitlab_user owner gitlab rejected>merged") {
		t.Errorf("events:\n%s", events)
	}

	// Another request of the same Capacity is open.
	t.merged(t.ask(t.alice, capacity.Create, "team-c"), 3)
	r = reject(t.ask(t.alice, capacity.Change, "team-c"), 4)
	t.wantState(r, "rejected living")
	taken = t.accept(t.ask(t.alice, capacity.Release, "team-c"))
	t.decide(1, seen(r, 4, capacity.Open, 2))
	t.wantState(r, "rejected living")
	t.wantState(taken, "queued living")

	// It is not the newest, and is the open one.
	closed := seen(taken, 5, capacity.Closed, 3)
	closed.DecidedAt = time.Now().Add(time.Hour)
	t.decide(0, closed)
	t.decide(0, seen(r, 4, capacity.Open, 4))
	if latest, err := store.LatestRequest(t.Context(), t.server, "namespace", "team-c"); err != nil || latest.ID != r.ID || latest.Status != store.Submitted {
		t.Errorf("latest = %+v, %v", latest, err)
	}

	// Seen only once it was merged.
	r = reject(t.ask(t.alice, capacity.Create, "team-d"), 6)
	t.decide(0, seen(r, 6, capacity.Merged, 2))
	t.wantState(r, "merged living")
}

func TestSuperseded(t0 *testing.T) {
	t := newRequestTest(t0)
	create := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	other := t.merged(t.ask(t.alice, capacity.Create, "team-b"), 1)
	change := t.merged(t.ask(t.alice, capacity.Change, "team-a"), 2)
	t.wantState(create, "superseded living")
	t.sql("UPDATE request SET status = 'failed' WHERE id = '" + change.ID + "'")
	rejected := t.accept(t.ask(t.alice, capacity.Change, "team-a"))
	t.decide(0, seen(rejected, 3, capacity.Closed, 3))
	t.wantState(change, "failed living") // only a merge supersedes
	release := t.merged(t.ask(t.alice, capacity.Release, "team-a"), 5)
	t.wantState(change, "superseded living")
	t.wantState(release, "merged living")
	t.wantState(rejected, "rejected living")
	t.wantState(other, "merged living")
	if events := t.events(change); events[len(events)-1] != "request.superseded lifecycle server S a2p failed>superseded" {
		t.Errorf("events = %v", events)
	}
	// Merged before the last one, and seen after it.
	t.decide(0, seen(rejected, 3, capacity.Merged, 4))
	t.wantState(rejected, "superseded living")
	t.wantState(release, "merged living")
	// Asked for before the last one, and merged after it.
	older := t.accept(t.ask(t.alice, capacity.Change, "team-b"))
	t.decide(0, seen(older, 6, capacity.Closed, 6))
	newer := t.merged(t.ask(t.alice, capacity.Change, "team-b"), 7)
	t.decide(0, seen(older, 6, capacity.Merged, 8))
	t.wantState(older, "merged living")
	t.wantState(newer, "superseded living")
}

func TestFollower(t0 *testing.T) {
	t := newRequestTest(t0)
	from := func(projectID int64) time.Time {
		t.Helper()
		since, err := store.FollowFrom(t.Context(), t.server, projectID)
		if err != nil {
			t.Fatal(err)
		}
		return since
	}
	record := func(next time.Time, seen ...store.MergeRequest) ([]store.Unsettled, error) {
		return store.RecordDecisions(t.Context(), t.server, project, next, seen...)
	}
	if since := time.Since(from(project)); since < time.Hour || since > time.Hour+time.Minute {
		t.Errorf("without a request: from %v ago", since)
	}
	a, b := t.accept(t.ask(t.alice, capacity.Create, "team-a")), t.accept(t.ask(t.alice, capacity.Create, "team-b"))
	t.sql("UPDATE request SET created_at = '2026-12-01T09:00:00Z' WHERE id = '" + a.ID + "'")
	if since := from(project); !since.Equal(gitlabTime(-120)) {
		t.Errorf("before the first call: %v", since)
	}

	// What nobody recorded is said, and the rest recorded.
	unknown := seen(&store.Request{Branch: "a2p/namespace/x/req-x"}, 8, capacity.Merged, 1)
	left, err := record(gitlabTime(9), seen(a, 1, capacity.Merged, 1), unknown, seen(b, 2, capacity.Closed, 1))
	if err != nil || len(left) != 1 || left[0].Known || left[0].Number != 8 {
		t.Errorf("unsettled %+v, %v", left, err)
	}
	t.wantState(a, "merged living")
	t.wantState(b, "rejected ended")
	if _, err := record(gitlabTime(5)); err != nil || !from(project).Equal(gitlabTime(9)) {
		t.Errorf("the place went back to %v, %v", from(project), err)
	}
	if from(8).Equal(gitlabTime(9)) {
		t.Error("another project has the same place")
	}
	// The branch of the same name in another project is another one.
	if left, err := store.RecordDecisions(t.Context(), t.server, 8, time.Time{}, seen(b, 2, capacity.Merged, 3)); err != nil || len(left) != 1 || left[0].Known {
		t.Errorf("another project: %+v, %v", left, err)
	}

	// A GitLab that was built again can give the same branch once more: the last request has it.
	t.sql("UPDATE request SET branch = 'x'")
	if found, err := store.RequestsOf(t.Context(), t.server, project, []string{"x", "y"}); err != nil || len(found) != 1 || found["x"].ID != b.ID {
		t.Errorf("requests of a branch: %+v, %v", found, err)
	}
	if found, err := store.RequestsOf(t.Context(), t.server, 8, []string{"x"}); err != nil || len(found) != 0 {
		t.Errorf("requests of a branch of another project: %+v, %v", found, err)
	}

	// All or none, with the place.
	t.sql("ALTER TABLE event ADD CONSTRAINT full_disk CHECK (type <> 'request.merged') NOT VALID")
	c, d := t.accept(t.ask(t.alice, capacity.Create, "team-c")), t.accept(t.ask(t.alice, capacity.Create, "team-d"))
	before := everything(t.T, t.admin)
	if _, err := record(gitlabTime(20), seen(c, 3, capacity.Closed, 1), seen(d, 4, capacity.Merged, 1)); err == nil {
		t.Error("recorded without its event")
	}
	if everything(t.T, t.admin) != before {
		t.Error("a part was recorded")
	}
}

// Two servers see the same decisions while a third one still delivers.
func TestDecisionsAtOnce(t0 *testing.T) {
	t := newRequestTest(t0)
	for round := range 10 {
		var all []*store.Request
		var page []store.MergeRequest
		for i := range 5 {
			r := t.accept(t.ask(t.alice, capacity.Create, fmt.Sprint("team-", round, "-", i)))
			all, page = append(all, r), append(page, seen(r, i+1, capacity.Merged, i+1))
		}
		backwards := []store.MergeRequest{page[4], page[3], page[2], page[1], page[0]}
		at(7, func(i int) {
			var err error
			switch {
			case i < 5:
				_, err = store.RecordDelivery(t.Context(), t.server, all[i], seen(all[i], i+1, capacity.Open, 0))
			default:
				_, err = store.RecordDecisions(t.Context(), t.other, project, gitlabTime(i), [][]store.MergeRequest{page, backwards}[i-5]...)
			}
			if err != nil {
				t.Error(err)
			}
		})
		for _, r := range all {
			t.wantState(r, "merged living")
			if n := len(t.events(r)); n != 5 {
				t.Errorf("%d events: %v", n, t.events(r))
			}
		}
	}
}

// A connection that is lost during the commit leaves the caller without the answer.
func TestCommitLost(t0 *testing.T) {
	t := newRequestTest(t0)
	t.sql(`CREATE FUNCTION lost() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$ BEGIN PERFORM pg_terminate_backend(pg_backend_pid()); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER lost AFTER INSERT ON request DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION lost()`)
	a := t.ask(t.alice, capacity.Create, "team-a")
	if _, accepted, err := store.Accept(t.Context(), t.server, a); accepted || !errors.Is(err, store.ErrOutcomeUnknown) {
		t.Errorf("accepted = %v, %v", accepted, err)
	}
	t.sql("DROP TRIGGER lost ON request")
	t.accept(a)
}

// Each act fails as a whole when its event cannot be written.
func TestRequestWithoutEvent(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.accept(t.ask(t.alice, capacity.Create, "team-a"))
	t.sql("ALTER TABLE event ADD CONSTRAINT full_disk CHECK (false) NOT VALID")
	before := everything(t.T, t.admin)
	_, _, accepted := store.Accept(t.Context(), t.server, t.ask(t.alice, capacity.Create, "team-b"))
	_, delivered := store.RecordDelivery(t.Context(), t.server, r, seen(r, 1, capacity.Open, 1))
	_, decided := store.RecordDecisions(t.Context(), t.server, project, gitlabTime(1), seen(r, 1, capacity.Closed, 1))
	for i, err := range []error{accepted, delivered, decided,
		store.RecordCommit(t.Context(), t.server, r, "c0"),
		store.RetryLater(t.Context(), t.server, r, "x", true),
		store.GiveUp(t.Context(), t.server, r, "x"),
	} {
		if err == nil || errors.Is(err, store.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "full_disk") {
			t.Errorf("act %d: %v", i, err)
		}
	}
	if after := everything(t.T, t.admin); after != before {
		t.Errorf("an act without its event:\n%s\nbefore:\n%s", after, before)
	}
}

// What a server that was taken over could try with its role, on each column.
func TestServerCannotForgeRequests(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	of := func(columns string) map[string]bool {
		all := map[string]bool{}
		for _, column := range strings.Fields(columns) {
			all[column] = true
		}
		return all
	}
	state := " merge_request merge_request_url gitlab_updated_at submitted_at decided_at decided_by merged_sha pipeline_id pipeline_url refusals refused_since next_attempt_at last_error"
	may := map[string]map[string]map[string]bool{
		"capacity": {"INSERT": of("uid kind name agent_id module format placement"), "UPDATE": of(`ended_at phase reason phase_since observation observed_at next_observation_at
			observation_lease_until observation_number observation_failures observation_error`)},
		"request": {
			"INSERT": of(`id capacity_uid agent_id actor_id action parameters previous_parameters policy_version correlation_id key_digest fingerprint
				status project_id branch attempts lease_until settings`),
			"UPDATE": of("status reason project_id commit_sha attempts lease_until updated_at run_id run_url run_revision run_began_at run_ended_at" + state),
		},
		"follower":  {"INSERT": of("project_id since"), "UPDATE": of("since")},
		"placement": {"INSERT": of("name provider account region cluster")},
	}
	columns := 0
	for table, rights := range may {
		for _, column := range list(t.T, t.admin, "SELECT column_name::text FROM information_schema.columns WHERE table_schema = 'public' AND table_name = '"+table+"'") {
			columns++
			for right, sql := range map[string]string{
				"UPDATE": "UPDATE " + table + " SET " + column + " = " + column + " WHERE false",
				"INSERT": "INSERT INTO " + table + " (" + column + ") SELECT " + column + " FROM " + table + " WHERE false",
			} {
				if !rights[right][column] {
					refused(t.T, "server", t.server, sql)
				} else if _, err := t.server.Exec(t.Context(), sql); err != nil {
					t.Errorf("%s: %v", sql, err)
				}
			}
		}
		// A lock on a table would stop everybody.
		for _, mode := range []string{"ROW EXCLUSIVE", "SHARE", "ACCESS EXCLUSIVE"} {
			err := pgx.BeginFunc(t.Context(), t.server, func(tx pgx.Tx) error {
				_, err := tx.Exec(t.Context(), "LOCK TABLE "+table+" IN "+mode+" MODE")
				return err
			})
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("lock of %s, %s: %v", table, mode, err)
			}
		}
	}
	if columns != 6+10+2+1+34+5+1+2+6 {
		t.Errorf("%d columns", columns)
	}

	// A request in the name of an administrator, or of another agent.
	const insert = "INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch) VALUES "
	for _, actor := range []string{t.db.AdminName, t.bob.ID} {
		if _, err := t.server.Exec(t.Context(), insert+"('req-x', $1, $2, $3, 'release', 'queued', 'x')", r.CapacityUID, t.alice.ID, actor); err == nil {
			t.Errorf("recorded a request by %s", actor)
		}
	}
	if _, err := t.admin.Exec(t.Context(), `INSERT INTO request (id, capacity_uid, agent_id, actor_type, actor_id, action, status, branch)
		VALUES ('req-y', $1, $2, 'administrator', session_user, 'release', 'queued', 'y')`, r.CapacityUID, t.alice.ID); err != nil {
		t.Errorf("an administrator's request: %v", err)
	}
	// What the server says of that one is the server's.
	mine := t.lease(t.server, project, "req-y")
	if mine == nil || mine.ActorType != "administrator" {
		t.Fatalf("leased = %+v", mine)
	}
	t.deliver(mine, seen(mine, 2, capacity.Open, 1))
	if got := t.events(mine); !slices.Equal(got, []string{"request.submitted gitlab_write server S a2p queued>submitted"}) {
		t.Errorf("events = %v", got)
	}

	// The types of events are fixed, each with its category.
	for _, event := range []string{"'request.invented', 'lifecycle'", "'request.merged', 'intent'", "'capacity.ended', 'provider_observation'"} {
		if _, err := t.server.Exec(t.Context(), "INSERT INTO event (type, category, actor_type, actor_id, source) VALUES ("+event+", 'server', 'x', 'a2p')"); err == nil || !strings.Contains(err.Error(), `"event_type"`) {
			t.Errorf("event %s: %v", event, err)
		}
	}
}

// A server that keeps every lock it can take on the requests of an agent does not keep an
// administrator from acting on the agent.
func TestServerCannotStopAdministrator(t0 *testing.T) {
	t := newRequestTest(t0)
	t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.sql("INSERT INTO follower VALUES (7, now())")
	err := pgx.BeginFunc(t.Context(), t.server, func(tx pgx.Tx) error {
		for _, sql := range []string{
			"SELECT pg_advisory_xact_lock(hashtextextended('" + t.alice.ID + "', 0))",
			"SELECT FROM capacity FOR UPDATE", "SELECT FROM request FOR UPDATE", "SELECT FROM follower FOR UPDATE",
			"INSERT INTO capacity (uid, kind, name, agent_id) VALUES ('cap-x', 'namespace', 'x', '" + t.alice.ID + "')",
			`INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, policy_version, status, branch)
				VALUES ('req-x', 'cap-x', '` + t.alice.ID + `', '` + t.alice.ID + `', 'release', 1, 'queued', 'x')`,
		} {
			if _, err := tx.Exec(t.Context(), sql); err != nil {
				return fmt.Errorf("%s: %w", sql, err)
			}
		}
		setStatus(t.T, t.admin, "alice", store.Suspended)
		update(t.T, t.admin, "alice", store.AgentChanges{Policy: cpu(700)})
		setStatus(t.T, t.admin, "alice", store.Active)
		rotate(t.T, t.admin, "alice", 0)
		setStatus(t.T, t.admin, "alice", store.Revoked)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// No value that the server's role may write stops who reads the requests.
func TestServerCannotStopReaders(t0 *testing.T) {
	t := newRequestTest(t0)
	r := t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.sql("INSERT INTO follower VALUES (7, now())")
	for _, column := range []string{"gitlab_updated_at", "submitted_at", "decided_at", "refused_since", "next_attempt_at", "lease_until", "updated_at"} {
		for _, at := range []string{"infinity", "-infinity"} {
			refusedValue(t, "UPDATE request SET "+column+" = '"+at+"'")
		}
	}
	for _, column := range []string{"ended_at", "phase_since", "observed_at", "next_observation_at", "observation_lease_until"} {
		refusedValue(t, "UPDATE capacity SET "+column+" = 'infinity'")
	}
	refusedValue(t, "UPDATE capacity SET phase = 'other'")
	refusedValue(t, "UPDATE capacity SET observation_failures = 2147483647")
	refusedValue(t, "UPDATE capacity SET observation_number = 9223372036854775807")
	refusedValue(t, "UPDATE capacity SET reason = 'Two words'")
	for _, column := range []string{"attempts", "refusals"} { // one more would not be an integer
		refusedValue(t, "UPDATE request SET "+column+" = 2147483647")
		refusedValue(t, "UPDATE request SET "+column+" = -1")
	}
	refusedValue(t, "UPDATE follower SET since = '-infinity'")
	for i, value := range []string{`[1]`, `"x"`, `1`, `null`, `{"a": 1.5}`, `{"a": 1.0}`, `{"a": 1e30}`, `{"a": null}`, `{"a": {"b": 1}}`, `{"a": [1]}`, `{"a": true}`, `{"a": 1, "b": {}}`,
		`{"a\n": 1}`, `{"a": "", "b": []}`} {
		if value != "null" { // a file that a2p does not understand
			refusedValue(t, `UPDATE capacity SET observation = observation || '{"parameters": `+value+`}'`)
		}
		for _, column := range []string{"parameters", "previous_parameters"} {
			other := map[string]string{"parameters": "previous_parameters", "previous_parameters": "parameters"}[column]
			refusedValue(t, fmt.Sprintf(`INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, %s, %s, status, branch)
				VALUES ('req-%d', '%s', '%s', '%[5]s', 'change', '%s', '{}', 'not_submitted', 'x')`, column, other, i, r.CapacityUID, t.alice.ID, value))
		}
	}
	for _, value := range []string{
		`[]`, `1`, `null`, `"x"`, `{"on_main": "true"}`, `{"commit": 1}`, `{"request": {}}`, `{"plan": null}`, `{"mergeability": ["x"]}`,
		`{"conditions": {}}`, `{"conditions": null}`, `{"conditions": [1]}`, `{"conditions": [[]]}`, `{"conditions": [{"type": "Accepted"}, {"type": 1}]}`, `{"conditions": [{"type": {}}]}`,
		`{"resources": null}`, `{"resources": ["x"]}`, `{"resources": [{"kind": null}]}`, `{"resources": [{"state": ["matching"]}]}`,
		`{"projected": null}`, `{"projected": {}}`, `{"projected": [1]}`, `{"projected": [{"type": 1}]}`,
	} {
		if value[0] == '{' {
			refusedValue(t, "UPDATE capacity SET observation = observation || '"+value+"'")
		} else {
			refusedValue(t, "UPDATE capacity SET observation = '"+value+"'")
		}
	}
	if _, err := t.server.Exec(t.Context(), `UPDATE capacity SET observation = '{"on_main": true, "parameters": null, "commit": "", "request": "x", "plan": "", "mergeability": "",
		"conditions": [{"type": "", "x": "\"}"}, {}], "resources": [{"kind": "a"}], "later": [1]}'`); err != nil {
		t.Error(err)
	}
	if o, err := store.OwnCapacity(t.Context(), t.admin, t.alice.ID, "namespace", "team-a"); err != nil || !o.Seen.OnMain || len(o.Seen.Conditions) != 2 || o.Seen.Resources[0].Kind != "a" {
		t.Errorf("%+v, %v", o, err)
	}
	if _, err := t.server.Exec(t.Context(), `INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, parameters, status, branch)
		VALUES ('req-x', $1, $2, $2, 'change', '{"a": -5, "b_2": "x\"}\\ é\n", "c": ""}', 'not_submitted', 'x')`, r.CapacityUID, t.alice.ID); err != nil {
		t.Error(err)
	}
	all, err := store.AllRequests(t.Context(), t.admin)
	if err != nil || len(all) != 2 || all[1].Parameters["b_2"] != "x\"}\\ é\n" || all[1].Parameters["a"] != -5 {
		t.Errorf("%+v, %v", all, err)
	}
}

func refusedValue(t *requestTest, sql string) {
	t.Helper()
	_, err := t.server.Exec(t.Context(), sql)
	if refused, ok := errors.AsType[*pgconn.PgError](err); !ok || refused.Code != "23514" {
		t.Errorf("%s: %v, want a check to refuse it", sql, err)
	}
}

// The import ends a connection of the server that keeps a lock, whatever it holds.
func TestServerCannotStopImport(t0 *testing.T) {
	t := newRequestTest(t0)
	t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.sql("INSERT INTO follower VALUES (7, now())")
	alice := "'" + t.alice.ID + "'"
	past := store.Past{
		Record: capacity.Record{
			Capacity: "namespace.x", Kind: "namespace", Name: "x", Action: capacity.Create, Agent: "alice", AgentID: t.alice.ID,
			Parameters: capacity.Parameters{"pods": 1}, Request: strings.Repeat("1", 64), Fingerprint: strings.Repeat("2", 64),
		},
		MergeRequest: store.MergeRequest{Branch: "a2p/namespace/x/1", Number: 9, SubmittedAt: gitlabTime(5), State: capacity.Open, UpdatedAt: gitlabTime(5)},
	}
	for _, apply := range []bool{false, true} {
		for _, held := range [][]string{
			{
				"INSERT INTO capacity (uid, kind, name, agent_id) VALUES ('cap-x', 'namespace', 'x', " + alice + ")",
				`INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, policy_version, status, branch)
					VALUES ('req-x', 'cap-x', ` + alice + ", " + alice + ", 'release', 1, 'queued', 'x')",
				"INSERT INTO event (type, category, actor_type, actor_id, source, agent_id, capacity_uid, request_id) VALUES ('request.accepted', 'intent', 'agent', 'x', 'a2p', " + alice + ", 'cap-x', 'req-x')",
			},
			{"SELECT FROM capacity FOR UPDATE", "SELECT FROM request FOR UPDATE"}, {"SELECT FROM follower FOR UPDATE"},
		} {
			tx, err := t.server.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, sql := range held {
				if _, err := tx.Exec(t.Context(), sql); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			if _, err := store.Import(t.Context(), t.admin, store.Takeover{ProjectID: project, Since: gitlabTime(6), Unknown: []store.Past{past}}, apply); err != nil {
				t.Errorf("apply = %v: %v", apply, err)
			}
			_ = tx.Rollback(t.Context())
		}
	}
	if got := value(t.T, t.admin, "SELECT count(*)::text FROM request WHERE actor_type = 'import'"); got != "1" {
		t.Errorf("%s requests were imported", got)
	}
}

// One request that the server's role has spoilt does not keep the others from GitLab.
func TestOneRequestCannotStopTheOthers(t0 *testing.T) {
	t := newRequestTest(t0)
	spoilt, other := t.accept(t.ask(t.alice, capacity.Create, "team-a")), t.accept(t.ask(t.alice, capacity.Create, "team-b"))
	t.leaseEnds()
	if _, err := t.server.Exec(t.Context(), "UPDATE request SET attempts = 1000000000, next_attempt_at = '2020-01-01' WHERE id = $1", spoilt.ID); err != nil {
		t.Fatal(err)
	}
	if r := t.lease(t.server, project, ""); r == nil || r.ID != other.ID {
		t.Errorf("leased %+v", r)
	}
}
