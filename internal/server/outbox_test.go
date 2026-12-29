package server

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

const (
	commitCall       = "/repository/commits"
	mergeRequestCall = "/merge_requests"
	teamAFile        = "terraform/platform/capacity/team-a.json"
)

// request is the state of the only request, with the class of its last failure.
func (w *world) request() string {
	w.t.Helper()
	return w.query("SELECT concat_ws(' ', status, reason, merge_request, last_error) FROM request")
}

func (w *world) wantRequest(want string) {
	w.t.Helper()
	if got := w.request(); got != want {
		w.t.Fatalf("the request is %q, want %q", got, want)
	}
}

// expire lets the time of every lease and every pause pass.
func (w *world) expire() {
	w.t.Helper()
	w.exec("UPDATE request SET lease_until = now(), next_attempt_at = NULL WHERE status = 'queued'")
}

// The table of the design: the server is killed at each point of the first delivery, and another
// one goes on. A killed server is one that reaches neither GitLab nor the database any more.
func TestKilled(t *testing.T) {
	merged := func(w *world) { w.gitlab.merge(1) }
	for _, tt := range []struct {
		name          string
		call          string
		after, answer bool // GitLab did it; and its answer arrived
		meanwhile     func(*world)
		writes        int // that arrived, of both servers
		want          string
	}{
		{"before the commit", commitCall, false, false, nil, 2, "submitted 1"},
		{"after the commit, answer lost", commitCall, true, false, nil, 3, "submitted 1"},
		{"before the commit is recorded", commitCall, true, true, nil, 3, "submitted 1"},
		{"before the merge request", mergeRequestCall, false, false, nil, 3, "submitted 1"},
		{"after the merge request, answer lost", mergeRequestCall, true, false, nil, 2, "submitted 1"},
		{"before the last write to the database", mergeRequestCall, true, true, nil, 2, "submitted 1"},
		{"the same, and merged meanwhile", mergeRequestCall, true, true, merged, 2, "merged 1"},
		{"the same, and closed meanwhile", mergeRequestCall, true, true, func(w *world) { w.gitlab.requests[0].state = "closed" }, 2, "rejected 1"},
		{"the same, and GitLab built again from a copy of main", mergeRequestCall, true, true, func(w *world) { merged(w); w.gitlab.requests = nil }, 2, "merged"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, database := newRelayedWorld(t)
			kill := func(r *http.Request) int {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, tt.call) {
					return 0
				}
				database.stop()
				if tt.answer {
					return 0
				}
				return cut
			}
			if tt.after {
				w.gitlab.set(nil, kill)
			} else {
				w.gitlab.set(kill, nil)
			}
			w.want(w.create("alice", 1), 503, "outcome_unknown")
			w.wantRequest("queued")
			w.gitlab.set(nil, nil)
			database.start(false)
			if tt.meanwhile != nil {
				tt.meanwhile(w)
			}
			w.server = w.start()

			writes := w.writes()
			if w.server.deliverNext(t.Context()) || w.writes() != writes {
				t.Fatal("the lease of the killed server was not respected")
			}
			w.expire()
			w.deliver(1)
			w.wantRequest(tt.want)
			w.wantWrites(tt.writes)
			if len(w.gitlab.made) != 1 || len(w.gitlab.requests) > 1 {
				t.Errorf("%d branches and %d merge requests", len(w.gitlab.made), len(w.gitlab.requests))
			}
			if got := w.query("SELECT count(*)::text || (SELECT id FROM agent WHERE name = 'alice') FROM capacity WHERE ended_at IS NULL"); !strings.HasPrefix(tt.want, "rejected") && got != "1"+w.id("alice") {
				t.Errorf("living Capacities: %s", got)
			}
			a := w.create("alice", 1)
			if tt.want == "merged" {
				w.want(a, 503, "outcome_unknown") // there is no number for a receipt
			} else if w.want(a, 202, ""); w.create("alice", 1).raw != a.raw {
				t.Error("two receipts")
			}
			if strings.HasPrefix(tt.want, "merged") {
				w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
				w.wantPhase("ready observed")
				w.want(w.change("alice", 2), 202, "")
				w.gitlab.merge(len(w.gitlab.requests))
				w.want(w.release("alice", 3), 202, "")
			}
		})
	}
}

// The database fails before, and during, the commit of the transaction.
func TestDatabaseFails(t *testing.T) {
	fail := func(t *testing.T, how func(*relay)) *world {
		w, database := newRelayedWorld(t)
		w.gitlab.set(on(http.MethodGet, commitCall, 0), func(r *http.Request) int { // the last read of the checks
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, commitCall) {
				how(database)
			}
			return 0
		})
		return w
	}
	t.Run("before", func(t *testing.T) {
		w := fail(t, (*relay).stop)
		w.want(w.create("alice", 1), 503, "upstream_unavailable")
		w.wantWrites(0)
		if n := w.query("SELECT count(*)::text FROM request"); n != "0" {
			t.Errorf("%s requests", n)
		}
	})
	for name, arrives := range map[string]bool{"the commit is lost": false, "its answer is lost": true} {
		t.Run(name, func(t *testing.T) {
			w := fail(t, func(r *relay) { r.cutCommit(arrives) })
			w.want(w.create("alice", 1), 503, "outcome_unknown")
			w.wantWrites(0)
			count, want := "", map[bool]string{true: "1", false: "0"}[arrives]
			for range 100 { // the server can give up before PostgreSQL has read the COMMIT
				if count = w.query("SELECT count(*)::text FROM request"); count == want {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if count != want {
				t.Errorf("%s requests", count)
			}
			w.gitlab.set(nil, nil)
			w.expire()
			w.want(w.create("alice", 1), 202, "")
			w.once()
		})
	}
}

// Nothing depends on the agent or on the server that accepted the request.
func TestGitLabDown(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			w.gitlab.set(func(*http.Request) int { return cut }, nil)
			return cut
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	for range 8 {
		w.deliver(1)
	}
	w.wantRequest("queued upstream_unavailable")
	if n := w.query("SELECT count(*)::text FROM event WHERE type = 'request.delivery_failed'"); n != "1" {
		t.Errorf("%s events for one failure", n)
	}
	if pause := w.query("SELECT (next_attempt_at - updated_at)::text FROM request"); pause != "00:01:00" || time.Minute+deliverEvery > 75*time.Second {
		t.Errorf("the next attempt is after %s, and up to %s", pause, deliverEvery)
	}
	w.gitlab.set(func(*http.Request) int { return 401 }, nil)
	w.deliver(1)
	w.wantRequest("queued upstream_refused")
	w.gitlab.set(nil, nil)
	w.wantWrites(0)

	// The agent never returns, and the server stops while it delivers.
	reached, free := make(chan struct{}), make(chan struct{})
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, mergeRequestCall) {
			close(reached)
			<-free
		}
		return 0
	}, nil)
	w.expire()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	_, ended := w.serving(ctx)
	<-reached
	stop()
	select {
	case err := <-ended:
		t.Errorf("the server did not wait for the delivery: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(free)
	if err := <-ended; err != nil {
		t.Error(err)
	}
	w.wantRequest("submitted 1")
	w.once()
	if lines := w.logs.lines(t, "write"); len(lines) != 2 || lines[1]["outcome"] != "completed" || lines[1]["agent"] != "alice" || lines[1]["request_id"] != lines[0]["request_id"] {
		t.Errorf("log: %v", lines)
	}
}

// waiting is a world with a request whose branch exists, and which nobody works on.
func waiting(t *testing.T, action string) *world {
	w := newWorld(t)
	if action == capacity.Create {
		w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
		w.want(w.create("alice", 1), 503, "outcome_unknown")
	} else {
		w.ready()
		w.follow()
		w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
		w.want(w.change("alice", 2), 503, "outcome_unknown")
	}
	w.gitlab.set(nil, nil)
	return w
}

// Two servers want the same request at once, again and again.
func TestDeliveredOnce(t *testing.T) {
	w := waiting(t, capacity.Create)
	servers := []*Server{w.server, w.start(), w.start()}
	w.expire()
	found := make(chan bool, 30)
	for i := range cap(found) {
		go func() { found <- servers[i%3].deliverNext(t.Context()) }()
	}
	n := 0
	for range cap(found) {
		if <-found {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d attempts", n)
	}
	w.once()
	w.wantWrites(3)
}

func TestMergeRequestByHand(t *testing.T) {
	for _, action := range []string{capacity.Create, capacity.Change} {
		t.Run(action, func(t *testing.T) {
			byHand := func() (*world, *fakeRequest) {
				w := waiting(t, action)
				m := &fakeRequest{number: len(w.gitlab.requests) + 1, state: "opened", author: "mallory", branch: w.gitlab.made[len(w.gitlab.made)-1]}
				w.gitlab.requests = append(w.gitlab.requests, m)
				w.deliver(1)
				if got := w.query("SELECT status || ' ' || last_error FROM request ORDER BY created_at DESC LIMIT 1"); got != "queued merge_request_conflict" {
					t.Fatalf("the request is %q", got)
				}
				if lines := w.logs.lines(t, "the branch of a request has a merge request that the server did not make"); len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["branch"] != m.branch {
					t.Errorf("log: %v", lines)
				}
				return w, m
			}
			w, m := byHand()
			writes := w.writes()
			w.gitlab.merge(m.number)
			w.deliver(1)
			w.wantWrites(writes)
			if got := w.query("SELECT status || ' ' || merged_sha FROM request ORDER BY created_at DESC LIMIT 1"); got != "merged "+sha(w.gitlab.head) || len(w.gitlab.requests) != m.number {
				t.Errorf("the request is %q, with %d merge requests", got, len(w.gitlab.requests))
			}
			w.want(w.release("alice", 5), 202, "")

			w, m = byHand()
			w.gitlab.edit(func() { m.state = "closed" })
			w.deliver(1)
			if last := w.gitlab.requests[len(w.gitlab.requests)-1]; last.author != "a2p-server" || last.branch != m.branch {
				t.Errorf("the server made no merge request of its own: %+v", last)
			}
		})
	}
}

// The branch is merged, and deleted, after the attempt looked for its commit on main.
func TestMergedDuringTheAttempt(t *testing.T) {
	w := waiting(t, capacity.Create)
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			w.gitlab.edit(func() {
				w.gitlab.push(w.gitlab.made[0])
				delete(w.gitlab.branches, w.gitlab.made[0])
			})
		}
		return 0
	}, nil)
	w.deliver(1)
	w.wantRequest("merged")
	w.want(w.create("bob", 2), 200, "name_unavailable")
}

// GitLab still worked on the first creation when the second was asked for.
func TestTwoMergeRequests(t *testing.T) {
	w := waiting(t, capacity.Create)
	w.gitlab.set(nil, func(r *http.Request) int {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, mergeRequestCall) {
			w.gitlab.edit(func() {
				twin := *w.gitlab.requests[0]
				twin.number = 2
				w.gitlab.requests = append(w.gitlab.requests, &twin)
			})
			return cut
		}
		return 0
	})
	w.deliver(1)
	w.gitlab.set(nil, nil)
	w.wantRequest("queued upstream_unavailable")
	w.deliver(1)
	w.wantRequest("submitted 1")
	w.gitlab.edit(func() { w.gitlab.requests[0].state = "closed" })
	w.gitlab.merge(2)
	w.want(w.change("alice", 2), 202, "")
	if got := w.query("SELECT status || ' ' || decided_by || ' ' || merged_sha FROM request WHERE action = 'create'"); got != "merged owner "+sha(2) {
		t.Errorf("the request is %q", got)
	}
}

func TestAgentRevokedInBetween(t *testing.T) {
	for _, status := range []string{store.Suspended, store.Revoked} {
		w := newWorld(t)
		w.gitlab.set(on(http.MethodPost, commitCall, 500), nil)
		w.want(w.create("alice", 1), 503, "outcome_unknown")
		w.gitlab.set(nil, nil)
		w.status("alice", status)
		w.deliver(1)
		w.wantRequest("not_submitted agent_inactive upstream_unavailable")
		w.wantWrites(0)
		w.want(w.create("bob", 2), 202, "")

		// What reached GitLab is the owner's to decide.
		w = waiting(t, capacity.Create)
		w.status("alice", status)
		w.deliver(1)
		w.wantRequest("submitted 1")
	}
	// Revoked during the checks: she is asked who she is again.
	w := newWorld(t)
	var once sync.Once // a name is looked for in several places
	w.gitlab.set(func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/raw") {
			once.Do(func() { w.status("alice", store.Revoked) })
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 401, "unauthorized")
	w.wantWrites(0)
}

// A policy that changes during the checks counts, and the request says which one allowed it.
func TestPolicyVersion(t *testing.T) {
	w := newWorld(t)
	lowered := false
	w.gitlab.set(func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/raw") && !lowered {
			lowered = true
			w.policy("alice", `{"kinds":{"namespace":{"max":{"cpu_millicores":400}}}}`)
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 200, "limit_exceeded")
	w.wantWrites(0)
	w.policy("alice", limited)
	w.want(w.create("alice", 1), 202, "")
	w.policy("alice", otherKind)
	if got := w.query("SELECT r.policy_version || ' ' || a.policy_version FROM request r JOIN agent a ON a.id = r.agent_id"); got != "3 4" {
		t.Errorf("versions of the request and of the agent: %s", got)
	}
}

func TestRefusedForGood(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.server.requestLimit = 450 * time.Millisecond // before the first pause of CreateMergeRequest ends
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, 400), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	for range 4 {
		w.deliver(1)
	}
	w.wantRequest("queued merge_request_refused")
	if n := w.query("SELECT refusals::text FROM request"); n != "5" { // but not for five minutes
		t.Errorf("%s refusals", n)
	}
	w.exec("UPDATE request SET refused_since = now() - interval '5 minutes', refusals = 3")
	w.deliver(1)
	w.wantRequest("queued merge_request_refused")
	w.server.requestLimit = 45 * time.Second
	w.deliver(1)
	w.wantRequest("not_submitted gitlab_refused merge_request_refused")
	w.gitlab.set(nil, nil)
	w.want(w.create("alice", 1), 202, "")
	if len(w.gitlab.made) != 2 || len(w.gitlab.requests) != 1 || w.gitlab.requests[0].branch != w.gitlab.made[1] {
		t.Errorf("branches %v, %d merge requests", w.gitlab.made, len(w.gitlab.requests))
	}
}

// GitLab refuses once: the checks are made again, and pass.
func TestRefusedOnce(t *testing.T) {
	for _, call := range []string{commitCall, mergeRequestCall} { // the second: its list of branches is late
		w := newWorld(t)
		refused := false
		w.gitlab.set(func(r *http.Request) int {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, call) && !refused {
				refused = true
				return 400
			}
			return 0
		}, nil)
		w.want(w.create("alice", 1), 202, "")
		w.once()
	}
}

func TestMergeRequestDeleted(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() { w.gitlab.requests[0].author = "former-account" })
	w.want(w.create("alice", 2), 200, "change_in_progress") // it is still the server's
	w.gitlab.set(on(http.MethodGet, "/merge_requests/1", 500), nil)
	w.gitlab.edit(func() { w.gitlab.requests = nil })
	w.want(w.create("alice", 2), 503, "upstream_unavailable")
	w.wantRequest("submitted 1")
	w.gitlab.set(nil, nil)
	w.want(w.create("alice", 2), 202, "")
	if got := w.query("SELECT status || ' ' || reason FROM request ORDER BY created_at LIMIT 1"); got != "rejected merge_request_gone" {
		t.Errorf("the first request is %q", got)
	}
}

// Another agent's creation comes between the checks of a request and its record.
func TestMergedWhileAnotherAsks(t *testing.T) {
	w := newWorld(t)
	other, done := w.start(), false
	w.gitlab.set(nil, func(r *http.Request) int {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, commitCall) && !done { // bob's last read
			done = true
			w.want(send(other, requestOf("alice", http.MethodPost, capacities, createA, key(1))), 202, "")
			w.gitlab.merge(1)
			w.follow()
		}
		return 0
	})
	w.want(w.create("bob", 2), 200, "name_unavailable")
	w.once()
	w.want(w.get("bob", teamA), 200, "not_found")
	w.wantPhase("drifted differs_from_main")
}

// The same key comes again while the first call is still being checked, then while it delivers.
func TestSameKeyAtOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		w := newWorld(t)
		second := make(chan reply, 1)
		started := false
		w.gitlab.set(func(r *http.Request) int {
			if r.Method == method && strings.HasSuffix(r.URL.Path, commitCall) && !started {
				started = true
				go func() { second <- w.create("alice", 1) }()
				if method == http.MethodGet { // it overtakes the first
					a := <-second
					second <- a
				} else {
					time.Sleep(100 * time.Millisecond)
				}
			}
			return 0
		}, nil)
		first := w.create("alice", 1)
		w.want(first, 202, "")
		if a := <-second; a.status != 202 || a.raw != first.raw {
			t.Errorf("the second call got %d %s", a.status, a.raw)
		}
		w.once()
		w.wantWrites(2)
	}
}

// A key from before the registry was recorded with the agent's name.
func TestFormerKey(t *testing.T) {
	w := newWorld(t)
	first := w.create("alice", 1)
	w.want(first, 202, "")
	w.exec("UPDATE request SET key_digest = $1", unhex(capacity.RequestDigest("alice", key(1))))
	if a := w.create("alice", 1); a.raw != first.raw {
		t.Errorf("got %d %s", a.status, a.raw)
	}
	w.want(w.release("alice", 1), 409, "idempotency_key_reused")
}

func TestRefusedWhileChecked(t *testing.T) {
	w := newWorld(t)
	for status, want := range map[int]reply{401: {status: 502, raw: "upstream_refused"}, 403: {status: 502, raw: "upstream_refused"}, 500: {status: 503, raw: "upstream_unavailable"}} {
		w.gitlab.set(func(*http.Request) int { return status }, nil)
		a := w.create("alice", 1)
		w.want(a, want.status, want.raw)
		if a.header.Get("Retry-After") == "" {
			t.Errorf("GitLab answers %d, and the agent is not told when to try again", status)
		}
	}
	if n := w.query("SELECT count(*)::text FROM request"); n != "0" {
		t.Errorf("%s requests were recorded", n)
	}
	if lines := w.logs.lines(t, "upstream"); len(lines) != 3 || !strings.Contains(fmt.Sprint(lines[0]["error"]), "GET /api/v4/projects/7/repository/files/") {
		t.Errorf("log: %v", lines)
	}
}

// What a request costs GitLab, and that nothing is left to do after it.
func TestCalls(t *testing.T) {
	w := newWorld(t)
	calls := func(a reply, most int) {
		t.Helper()
		w.want(a, 202, "")
		if w.gitlab.calls > most {
			t.Errorf("%d calls to GitLab, at most %d", w.gitlab.calls, most)
		}
		w.gitlab.calls = 0
	}
	calls(w.create("alice", 1), 6)
	calls(w.create("alice", 1), 0)
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	calls(w.change("alice", 2), 6)
	w.gitlab.edit(func() { w.gitlab.requests[1].state = "closed" })
	calls(w.release("alice", 3), 6)
	w.wantWrites(6)
	if w.server.deliverNext(t.Context()) {
		t.Error("something is left to deliver")
	}
	if state := w.gitlab.requests[2].state; state != "opened" {
		t.Errorf("the merge request is %s", state)
	}
	for range 61 { // GitLab allows 30 searches a minute
		w.wantPhase("ready observed")
		w.want(w.get("alice", capacities), 200, "")
	}
	w.wantWrites(6)
	if w.gitlab.searches != 0 {
		t.Errorf("%d searches", w.gitlab.searches)
	}
	types := w.query("SELECT string_agg(type || ' ' || actor_type, ', ' ORDER BY id) FROM event WHERE request_id = (SELECT id FROM request WHERE action = 'create')")
	if want := "request.accepted agent, capacity.phase_changed server, request.branch_created server, request.submitted server, request.merged gitlab_user, capacity.phase_changed server, capacity.observed server, capacity.observed server, capacity.phase_changed server, request.succeeded server"; types != want {
		t.Errorf("events: %s", types)
	}
}

// An agent keeps what it asked for whatever a file on main says, and nobody gets it from there.
func TestOwnerInAFile(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.gitlab.edit(func() {
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], w.id("alice"), w.id("bob"), 1)
		w.gitlab.files["terraform/platform/capacity/unknown.json"] = w.gitlab.files[teamAFile]
	})
	w.want(w.get("bob", teamA), 200, "not_found")
	w.want(w.get("bob", capacities+"/namespace.unknown"), 200, "not_found")
	w.want(w.send("bob", http.MethodPost, capacities, with("unknown", small), 1), 200, "name_unavailable")
	if a := w.get("bob", capacities); len(a.body["capacities"].([]any)) != 0 {
		t.Errorf("bob's list: %s", a.raw)
	}
	// Nor does it stay in the hands of alice, whose Capacity it is, while it names somebody else.
	w.observe()
	w.want(w.get("alice", teamA), 200, "not_found")
	if a := w.get("alice", capacities); len(a.body["capacities"].([]any)) != 0 {
		t.Errorf("alice's list: %s", a.raw)
	}
	writes := w.writes()
	w.want(w.release("bob", 2), 200, "not_found")
	w.want(w.change("alice", 2), 200, "not_found")
	w.want(w.release("alice", 3), 200, "not_found")
	w.wantWrites(writes)
	w.gitlab.edit(func() {
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], w.id("bob"), w.id("alice"), 1)
	})
	w.wantPhase("ready observed")
	w.want(w.release("alice", 4), 202, "")
}

// A commit that says of itself that it is a request's, and came with a merge request of another
// branch, is not the request's.
func TestForgedTrailer(t *testing.T) {
	w := waiting(t, capacity.Create)
	forged := fakeCommit{branch: "mine", message: "docs: x\n\nA2P-Request-Id: " + w.query("SELECT id FROM request") + "\n", action: "create", path: teamAFile, content: "{}"}
	w.gitlab.edit(func() {
		w.gitlab.branches["mine"] = forged
		w.gitlab.requests = append(w.gitlab.requests, &fakeRequest{number: 1, state: "opened", author: "mallory", branch: "mine"})
	})
	w.gitlab.merge(1)
	w.deliver(1)
	if got := w.query("SELECT status FROM request"); got != "submitted" {
		t.Errorf("the request is %s", got)
	}
}

func TestLatestCounts(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	for i, state := range []string{"closed", "opened", "closed", "merged", "merged"} {
		w.gitlab.edit(func() {
			m := *w.gitlab.requests[0]
			m.number, m.state = i+2, state
			w.gitlab.requests = append(w.gitlab.requests, &m)
		})
	}
	var got []int
	for _, hidden := range []string{"", "merged", "opened"} {
		w.gitlab.requests = slices.DeleteFunc(w.gitlab.requests, func(m *fakeRequest) bool { return m.number > 1 && m.state == hidden })
		if hidden == "opened" {
			w.gitlab.requests[0].state = "closed"
		}
		m, err := w.server.mergeRequestOf(t.Context(), w.gitlab.made[0])
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Number)
	}
	if !reflect.DeepEqual(got, []int{5, 1, 1}) {
		t.Errorf("the merge requests that count are %v", got)
	}
}
