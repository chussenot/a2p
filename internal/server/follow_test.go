package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/store"
)

const (
	conflictLine = "a merge request was opened again, and another request or agent has its place"
	unknownLine  = "GitLab has a merge request of the server that the registry does not know: a2p registry import records it"
)

func (w *world) follower() *follower { return &follower{w.server, map[int]time.Time{}} }

func (w *world) round(f *follower) {
	w.t.Helper()
	if err := f.round(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

// state brings a merge request to a state, by hand.
func (w *world) state(number int, state string) {
	w.gitlab.edit(func() { w.gitlab.requests[number-1].state = state })
}

// decisions is the state of each request, in their order, with who decided.
func (w *world) decisions() string {
	w.t.Helper()
	return w.query("SELECT string_agg(concat_ws(' ', status, reason, decided_by), ', ' ORDER BY created_at) FROM request")
}

func (w *world) wantDecisions(want string) {
	w.t.Helper()
	if got := w.decisions(); got != want {
		w.t.Fatalf("the requests are %q, want %q", got, want)
	}
}

func (w *world) place() string {
	w.t.Helper()
	return w.query("SELECT to_char(since AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS') FROM follower")
}

// listed is the names in the list of an agent.
func (w *world) listed(agent string) string {
	w.t.Helper()
	a := w.get(agent, capacities)
	w.want(a, 200, "")
	var names []string
	for _, c := range a.body["capacities"].([]any) {
		names = append(names, fmt.Sprint(c.(map[string]any)["name"]))
	}
	return strings.Join(names, " ")
}

// The owner decides while every server is stopped, then while one runs. No agent asks anything.
func TestDecisionsAreFollowed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i, name := range []string{"team-a", "team-b", "team-c"} {
		w.want(w.send("bob", http.MethodPost, capacities, with(name, small), i+1), 202, "")
	}
	w.gitlab.merge(1)
	w.state(2, "closed")
	start := time.Now()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	_, ended := w.serving(ctx)
	within := func(limit time.Duration, want string) {
		t.Helper()
		for w.decisions() != want {
			if time.Since(start) > limit {
				t.Fatalf("after %v the requests are %q, want %q", limit, w.decisions(), want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	within(4*time.Second, "merged owner, rejected owner, submitted")
	if got := w.query("SELECT merged_sha || to_char(decided_at AT TIME ZONE 'UTC', ' HH24:MI') FROM request WHERE merge_request = 1"); got != sha(2)+" 10:02" {
		t.Errorf("merged as %s", got)
	}
	if got := w.listed("bob"); got != "team-a team-c" {
		t.Errorf("the list is %q", got)
	}

	// GitLab does not answer for two rounds, which the log says once.
	w.gitlab.set(func(*http.Request) int { return 500 }, nil)
	time.Sleep(2*followEvery + time.Second)
	if lines := w.logs.lines(t, "upstream"); len(lines) != 1 || !strings.Contains(fmt.Sprint(lines[0]["error"]), "/merge_requests") {
		t.Errorf("log: %v", lines)
	}
	w.gitlab.set(nil, nil)
	w.gitlab.merge(3)
	w.state(2, "opened")
	start = time.Now()
	if followEvery+2*10*time.Second > 30*time.Second {
		t.Errorf("a round every %v", followEvery)
	}
	within(followEvery+3*time.Second, "merged owner, submitted, merged owner")
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// What was recorded stays, whatever GitLab loses then.
func TestMergeRequestsLost(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("bob", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.gitlab.merge(1)
	w.state(2, "closed")
	w.gitlab.set(func(r *http.Request) int {
		if r.URL.Query().Has("source_branch") { // the closed one is deleted after it was listed
			w.gitlab.edit(func() { w.gitlab.requests = w.gitlab.requests[:1] })
		}
		return 0
	}, nil)
	w.follow()
	w.gitlab.set(nil, nil)
	w.wantDecisions("merged owner, rejected owner")
	before := w.query("SELECT string_agg(r::text, ' ' ORDER BY id) FROM request r")
	w.gitlab.edit(func() { w.gitlab.requests, w.gitlab.branches = nil, map[string]fakeCommit{} })
	w.follow()
	w.want(w.get("bob", teamA), 200, "")
	w.want(w.create("alice", 3), 200, "name_unavailable")
	if after := w.query("SELECT string_agg(r::text, ' ' ORDER BY id) FROM request r"); after != before {
		t.Errorf("before %s, after %s", before, after)
	}
}

func TestReopenedAndMergedUnseen(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.wantDecisions("rejected owner")
	if got := w.listed("alice"); got != "" {
		t.Errorf("the list is %q", got)
	}
	w.gitlab.merge(1)
	w.follow()
	w.wantDecisions("merged owner")
	if got := w.listed("alice"); got != "team-a" {
		t.Errorf("the list is %q", got)
	}
	w.want(w.create("bob", 2), 200, "name_unavailable")
	w.want(w.change("alice", 3), 202, "")
}

// A closed creation is opened again, and even merged, after another agent asked for the name.
func TestNameGivenAway(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	conflicts := func(n int, decisions string) {
		t.Helper()
		f := w.follower()
		for range 3 {
			w.round(f)
		}
		w.follow()
		w.wantDecisions(decisions)
		if got := w.query("SELECT count(*)::text FROM event WHERE type = 'request.conflict'"); got != fmt.Sprint(n) {
			t.Errorf("%s events, want %d", got, n)
		}
		if lines := w.logs.lines(t, conflictLine); len(lines) != n || lines[n-1]["level"] != "ERROR" || lines[n-1]["merge_request"] != 1.0 || lines[n-1]["branch"] != w.gitlab.made[0] {
			t.Errorf("log: %v", lines)
		}
		if owner := w.query("SELECT a.name FROM capacity c JOIN agent a ON a.id = c.agent_id WHERE ended_at IS NULL"); owner != "bob" {
			t.Errorf("the owner is %s", owner)
		}
		if a, b := w.listed("alice"), w.listed("bob"); a != "" || b != "team-a" {
			t.Errorf("alice lists %q, bob %q", a, b)
		}
	}
	w.state(1, "opened")
	conflicts(1, "rejected owner, submitted")
	w.gitlab.merge(1)
	conflicts(2, "merged owner, submitted")
	if a := w.get("alice", teamA); a.phase() != "rejected closed_without_merge" { // as hers ended
		t.Errorf("alice sees %s", a.raw)
	}
	w.want(w.change("alice", 3), 200, "not_found")
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.observe()
	if b := w.get("bob", teamA); b.phase() != "requested awaiting_merge" {
		t.Errorf("bob sees alice's file: %s", b.raw)
	}
	if b := w.get("bob", capacities).body["capacities"].([]any)[0].(map[string]any); b["on_main"] != false {
		t.Errorf("bob lists alice's file: %v", b)
	}

	// Bob's creation cannot be merged any more. Once it is closed, main has the last word.
	w.state(2, "closed")
	w.follow()
	w.wantDecisions("merged owner, rejected owner")
	w.wantPhase("ready observed")
	w.want(w.release("bob", 4), 200, "not_found")
	w.want(w.release("alice", 5), 202, "")
}

// alice's creation was closed, bob had the name and gave it back, and alice's is opened again.
func TestNameGivenBack(t *testing.T) {
	for _, seen := range []string{"followed", "unseen", "taken off by hand", "imported"} {
		t.Run(seen, func(t *testing.T) {
			w := newWorld(t)
			w.want(w.create("alice", 1), 202, "")
			w.state(1, "closed")
			w.follow()
			w.want(w.create("bob", 2), 202, "")
			w.gitlab.merge(2)
			w.follow()
			if seen == "taken off by hand" {
				w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
			} else {
				w.want(w.release("bob", 3), 202, "")
				w.gitlab.merge(3)
				w.follow()
			}
			w.state(1, "opened")
			if seen == "followed" {
				w.follow()
				w.wantPhase("requested awaiting_merge")
			}
			w.gitlab.merge(1)
			w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
			if seen == "imported" {
				w.wantLeft(w.taken())
			} else {
				w.follow()
			}
			w.wantPhase("ready observed")
			if b := w.get("bob", teamA); b.phase() != "released place_taken" { // his ended without a look
				t.Errorf("bob sees %s", b.raw)
			}
			w.want(w.change("bob", 4), 200, "already_released")
			w.want(w.release("bob", 6), 200, "already_released")
			w.want(w.release("alice", 5), 202, "")
		})
	}
}

// What the owner decided before is no reason to take the name from who has it.
func TestOldMergeTakesNothing(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		m.state, m.merged, m.sha = "merged", m.created, sha(1)
	})
	w.follow()
	w.wantDecisions("merged owner, merged owner")
	w.observe()
	if a, b := w.listed("alice"), w.listed("bob"); a != "" || b != "team-a" {
		t.Errorf("alice lists %q, bob %q", a, b)
	}
}

// One agent: the first creation is opened again and merged, and the second cannot be made any more.
func TestFirstCreationMerged(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.create("alice", 2), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.follow()
	w.expire()
	w.deliver(1)
	if got := w.query("SELECT string_agg(concat_ws(' ', status, reason), ', ' ORDER BY created_at) FROM request"); got != "merged, not_submitted main_changed" {
		t.Errorf("the requests are %q", got)
	}
	w.wantPhase("ready observed")
	w.want(w.release("alice", 3), 202, "")
}

// GitLab refuses some of the calls that a page needs, always: what comes before is recorded.
func TestPageWithFailures(t *testing.T) {
	w := newWorld(t)
	w.policy("bob", `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
	for i := range 12 {
		w.want(w.send("bob", http.MethodPost, capacities, with(fmt.Sprint("team-", i), small), i+1), 202, "")
		w.state(i+1, "closed")
	}
	n := 0
	w.gitlab.set(func(r *http.Request) int {
		if r.URL.Query().Has("source_branch") {
			if n++; n%5 == 0 {
				return 429
			}
		}
		return 0
	}, nil)
	f := w.follower()
	for i, want := range []string{"10", "12"} { // the 5th and the 10th fail
		err := f.round(t.Context())
		if got := w.query("SELECT count(*)::text FROM request WHERE status = 'rejected'"); got != want || (err == nil) != (i == 1) {
			t.Errorf("round %d: %s are recorded, want %s: %v", i, got, want, err)
		}
	}
}

// The delivery was cut off after the merge request was made: the follower can be first.
func TestFollowedBeforeDelivered(t *testing.T) {
	for state, want := range map[string]string{"opened": "submitted 1", "closed": "rejected 1", "merged": "merged 1"} {
		w := newWorld(t)
		w.gitlab.set(nil, on(http.MethodPost, mergeRequestCall, cut))
		w.want(w.create("alice", 1), 503, "outcome_unknown")
		w.gitlab.set(nil, nil)
		if state == "merged" {
			w.gitlab.merge(1)
		} else {
			w.state(1, state)
		}
		w.follow()
		w.wantRequest(want)
		w.deliver(0)
		w.want(w.create("alice", 1), 202, "")
		w.once()
		w.wantWrites(2)
	}
}

// GitLab made two merge requests for one branch. The one that counts can be the one that was
// updated first.
func TestTwinsFollowed(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() {
		twin := *w.gitlab.requests[0]
		twin.number = 2
		w.gitlab.requests = append(w.gitlab.requests, &twin)
		w.gitlab.touch(&twin)
	})
	f := w.follower()
	then := func(number int, state, want string) {
		t.Helper()
		if state == "merged" {
			w.gitlab.merge(number)
		} else {
			w.gitlab.edit(func() {
				w.gitlab.requests[number-1].state = state
				w.gitlab.touch(w.gitlab.requests[number-1])
			})
		}
		for range 2 { // the second time from the overlap
			w.round(f)
			w.wantDecisions(want)
		}
		if n := w.query("SELECT merge_request::text FROM request"); n != "1" {
			t.Errorf("the receipt's number became %s", n)
		}
	}
	then(2, "opened", "submitted")
	then(2, "closed", "submitted") // 1 is open, and was updated before
	then(2, "opened", "submitted")
	then(1, "closed", "submitted") // 2 is open
	then(2, "opened", "submitted") // a label, say
	then(2, "closed", "rejected owner")
	then(2, "opened", "submitted")
	then(2, "closed", "rejected owner")
	then(1, "opened", "submitted")
	then(1, "closed", "rejected owner")
	then(2, "merged", "merged owner")
	then(1, "opened", "merged owner")
	then(1, "closed", "merged owner")
}

// strangers makes merge requests that the registry does not know, updated a second apart or at once.
func (w *world) strangers(n int, apart time.Duration) {
	w.gitlab.edit(func() {
		for range n {
			number := len(w.gitlab.requests) + 1
			w.gitlab.clock = w.gitlab.clock.Add(apart)
			w.gitlab.requests = append(w.gitlab.requests, &fakeRequest{
				number: number, state: "opened", shown: "opened", author: "a2p-server", branch: fmt.Sprint("a2p/namespace/former/", number), updated: w.gitlab.clock,
			})
		}
	})
}

// More than a page changed, also all in the same moment.
func TestPages(t *testing.T) {
	for _, apart := range []time.Duration{time.Second, 0} {
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.want(w.create("bob", 2), 200, "name_unavailable")
		w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 3), 202, "")
		w.follow()
		w.strangers(130, apart)
		w.gitlab.merge(1)
		w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[0]) })
		w.strangers(130, apart)
		w.state(2, "closed")

		// GitLab stops after the first page, then in the middle.
		pages := 0
		w.gitlab.set(func(r *http.Request) int {
			if !r.URL.Query().Has("updated_after") {
				return 0
			}
			if pages++; pages == 2 {
				return 500
			}
			return 0
		}, nil)
		f := w.follower()
		if err := f.round(t.Context()); err == nil {
			t.Error("a page was not read, and nobody says so")
		}
		w.wantDecisions("submitted, submitted")
		w.round(f)
		w.wantDecisions("merged owner, rejected owner")
		if pages > 8 { // five, and what the overlap reads again
			t.Errorf("%d pages for 262 merge requests", pages)
		}

		// Each stranger is named once, with what to do.
		lines := w.logs.lines(t, unknownLine)
		if len(lines) != 260 || lines[0]["level"] != "ERROR" || lines[0]["branch"] != w.gitlab.requests[2].branch {
			t.Errorf("%d lines", len(lines))
		}
		w.round(f)
		if lines = w.logs.lines(t, unknownLine); len(lines) != 260 {
			t.Errorf("%d lines after another round", len(lines))
		}
		w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[261]) })
		w.round(f)
		w.round(f)
		if lines = w.logs.lines(t, unknownLine); len(lines) != 261 || lines[260]["merge_request"] != 262.0 {
			t.Errorf("%d lines after an update", len(lines))
		}
	}
}

// Between two pages, a merge request of the first one is updated and leaves it: the others move up.
// And the registry does not take the first page once.
func TestPagesThatMove(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.follow()
	w.strangers(99, time.Minute)
	w.gitlab.merge(1)
	w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[0]) }) // the last of the first page
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[100]) }) // the first of the second
	w.state(101, "closed")
	w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[100]) })
	w.strangers(30, time.Minute)

	place := w.place()
	w.exec("ALTER TABLE event ADD CONSTRAINT full_disk CHECK (type <> 'request.merged') NOT VALID")
	if err := w.follower().round(t.Context()); err == nil || w.place() != place {
		t.Errorf("%v, and the place went from %s to %s", err, place, w.place())
	}
	w.exec("ALTER TABLE event DROP CONSTRAINT full_disk")

	pages := 0
	w.gitlab.set(func(r *http.Request) int {
		if r.URL.Query().Has("updated_after") {
			if pages++; pages == 2 {
				w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[1]) })
			}
		}
		return 0
	}, nil)
	w.follow()
	w.wantDecisions("merged owner, rejected owner")
	if pages != 2 {
		t.Errorf("%d pages", pages)
	}
}

// It was sent to another branch: its merge is not one into main.
func TestAnotherTarget(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		m.target, m.state, m.merged = "other", "merged", m.created
	})
	w.follow()
	w.wantDecisions("submitted")
	w.want(w.create("alice", 2), 202, "")
	w.wantDecisions("rejected merge_request_gone, submitted")
}

// The place never passes something that was not seen, and never goes back.
func TestPlace(t *testing.T) {
	w := newWorld(t)
	for i, name := range []string{"team-a", "team-b", "team-c", "team-d"} {
		w.want(w.send("bob", http.MethodPost, capacities, with(name, small), i+1), 202, "")
	}
	f := w.follower()
	w.round(f)
	if got := w.place(); got != "2026-12-24 10:03:00" { // the last was made at 10:04
		t.Errorf("the place is %s", got)
	}
	w.round(f)
	if got := w.place(); got != "2026-12-24 10:03:00" {
		t.Errorf("without news the place is %s", got)
	}

	// A full page of the last seconds, and a decision that GitLab shows after it but dates before.
	w.strangers(100, 100*time.Millisecond)
	last := w.gitlab.clock
	w.round(f)
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		m.state, m.shown, m.updated = "closed", "closed", last.Add(-50*time.Second)
	})
	w.round(f)
	w.wantDecisions("rejected owner, submitted, submitted, submitted")

	// Two servers: one gets an answer, and is slow to use it.
	other, once := follower{w.start(), map[int]time.Time{}}, false
	w.state(2, "closed")
	w.gitlab.set(nil, func(r *http.Request) int {
		if r.URL.Query().Has("updated_after") && !once {
			once = true
			w.state(2, "opened")
			w.gitlab.merge(3)
			w.round(&other)
		}
		return 0
	})
	place := w.place()
	w.round(f)
	w.gitlab.set(nil, nil)
	w.wantDecisions("rejected owner, submitted, merged owner, submitted")
	if got := w.place(); got <= place || got != w.gitlab.clock.Add(-time.Minute).Format("2006-01-02 15:04:05") {
		t.Errorf("the place was %s and is %s", place, got)
	}

	// The clock of GitLab was a day ahead for a moment.
	w.gitlab.edit(func() {
		w.gitlab.requests[3].mergeStatus = "conflict"
		w.gitlab.requests[3].updated = time.Now().Add(24 * time.Hour)
	})
	w.round(f)
	w.gitlab.edit(func() {
		m := w.gitlab.requests[1]
		m.state, m.shown, m.updated = "closed", "closed", time.Now()
	})
	w.round(f)
	w.wantDecisions("rejected owner, rejected owner, merged owner, submitted")

	// A first round starts before the oldest request that is not decided.
	w.exec("DELETE FROM follower")
	w.gitlab.edit(func() {
		m := w.gitlab.requests[3]
		m.state, m.shown, m.updated = "closed", "closed", time.Now()
	})
	w.exec("UPDATE request SET gitlab_updated_at = NULL WHERE merge_request = 4")
	w.follow()
	w.wantDecisions("rejected owner, rejected owner, merged owner, rejected owner")
}

// GitLab says that it is merged a moment before it says by whom.
func TestWhoDecidedComesLater(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	f := w.follower()
	w.round(f)
	w.gitlab.merge(1)
	var when time.Time
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		when, m.merged = m.merged, time.Time{}
		w.gitlab.touch(m)
	})
	w.strangers(100, time.Minute) // which would carry the place past it
	w.round(f)
	w.wantDecisions("submitted, submitted")
	w.gitlab.edit(func() { w.gitlab.requests[0].merged = when })
	w.round(f)
	w.wantDecisions("merged owner, submitted")

	// It never says so: the merge counts all the same.
	w.gitlab.merge(2)
	w.gitlab.edit(func() { w.gitlab.requests[1].merged = time.Time{} })
	w.round(f)
	w.round(f)
	w.wantDecisions("merged owner, merged")
}

// What the follower asks of GitLab does not grow with the requests that wait.
func TestCallsOfTheFollower(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.want(w.send("bob", http.MethodPost, capacities, with(fmt.Sprint("team-", i), small), i+1), 202, "")
	}
	f := w.follower()
	calls := func(want int) {
		t.Helper()
		w.gitlab.calls = 0
		w.round(f)
		if w.gitlab.calls != want {
			t.Errorf("%d calls, want %d", w.gitlab.calls, want)
		}
	}
	calls(1)
	calls(1)
	w.gitlab.merge(1)
	w.gitlab.merge(2)
	calls(1)
	w.state(3, "closed")
	calls(2) // whether another one of the branch counts
	calls(1)
	w.wantWrites(10)
	if w.gitlab.searches != 0 {
		t.Errorf("%d searches", w.gitlab.searches)
	}
}

// The name of an agent is for people: it takes nothing with it, and leaves nothing.
func TestAgentRenamed(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
	w.want(w.change("alice", 2), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	rename := func(agent, name string) {
		t.Helper()
		if _, err := store.UpdateAgent(t.Context(), w.admin, agent, store.AgentChanges{Name: &name}); err != nil {
			t.Fatal(err)
		}
	}
	rename("alice", "carol")
	rename("bob", "alice")
	// The tokens are those of before: token-alice is Carol's now, and token-bob is Alice's.
	w.deliver(1)
	w.want(w.change("alice", 2), 202, "")
	if got := w.get("alice", teamA); got.capacity()["owner"] != "carol" || got.phase() != "ready observed" {
		t.Errorf("%s", got.raw)
	}
	w.want(w.get("bob", teamA), 200, "not_found")
	w.want(w.release("bob", 3), 200, "not_found")
	w.gitlab.merge(2)
	w.want(w.release("alice", 3), 202, "")
	if author := w.gitlab.branches[w.gitlab.made[2]].author; author != "carol" {
		t.Errorf("the author is %s", author)
	}
}
