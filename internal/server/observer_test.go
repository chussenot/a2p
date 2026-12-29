package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
	"github.com/chussenot/a2p/internal/store/storetest"
	"github.com/chussenot/a2p/internal/ucp"
)

// seen is the phase of the living Capacity, or else of the last that ended, as it is recorded.
func (w *world) seen() string {
	w.t.Helper()
	return w.query("SELECT concat_ws(' ', phase, reason, CASE WHEN ended_at IS NOT NULL THEN 'ended' END) FROM capacity ORDER BY ended_at DESC NULLS FIRST LIMIT 1")
}

// wantSeen fails unless an observation gives this phase, and the requests are in these states.
func (w *world) wantSeen(phase, requests string) {
	w.t.Helper()
	w.observe()
	if got := w.seen(); got != phase {
		w.t.Fatalf("the phase is %q, want %q", got, phase)
	}
	if got := w.query("SELECT string_agg(concat_ws(' ', status, reason), ', ' ORDER BY created_at) FROM request"); got != requests {
		w.t.Fatalf("the requests are %q, want %q", got, requests)
	}
}

// phases are the transitions in the events, each with whose word it was.
func (w *world) phases() string {
	w.t.Helper()
	return w.query("SELECT string_agg(concat(new_state, ' ', data->>'reason', ' ', source), ', ' ORDER BY id) FROM event WHERE type = 'capacity.phase_changed'")
}

func (w *world) events(eventType string) string {
	w.t.Helper()
	return w.query("SELECT count(*)::text FROM event WHERE type LIKE $1", eventType)
}

// The server that runs does it all by itself: nobody reads.
func TestNobodyAsks(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	ctx, stop := context.WithCancel(t.Context())
	_, ended := w.serving(ctx)
	writes := w.writes()
	for range 100 {
		if w.query("SELECT status FROM request") == "succeeded" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
	if got := w.seen(); got != "ready observed" || w.query("SELECT status FROM request") != "succeeded" {
		t.Errorf("the phase is %s", got)
	}
	if age := w.query("SELECT (now() - observed_at < interval '1 minute')::text FROM capacity"); age != "true" {
		t.Error("the time is not that of the observation")
	}
	w.wantWrites(writes) // it only reads
}

func TestTransitionsOfAGroup(t *testing.T) {
	w := newGroupWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
	w.wantSeen("requested awaiting_merge", "submitted")
	w.argo(argo{compared: 1})
	w.gitlab.merge(1)
	w.follow()
	w.wantSeen("provisioning awaiting_execution", "merged") // a merge is no success
	w.argo(argo{compared: 2, own: "Synced", phase: "Succeeded", operation: 2, result: "Synced"})
	w.crossplane("Data team", 1, 0, "True", "True")
	w.wantSeen("reconciling awaiting_provider", "merged")
	w.crossplane("Data team", 1, 1, "True", "True")
	w.wantSeen("ready observed", "succeeded")

	// Overnight.
	w.crossplane("Data team", 1, 1, "False", "False")
	w.wantSeen("degraded provider_error", "succeeded")
	w.crossplane("Data team", 1, 1, "True", "True")
	w.wantSeen("ready observed", "succeeded")
	if got, want := w.phases(), "requested awaiting_merge gitlab, provisioning awaiting_execution gitlab, reconciling awaiting_provider crossplane, "+
		"ready observed crossplane, degraded provider_error crossplane, ready observed crossplane"; got != want {
		t.Errorf("the transitions are %s", got)
	}
	if n := w.query("SELECT count(*)::text FROM event WHERE type = 'capacity.phase_changed' AND data->>'observed_at' IS NOT NULL"); n != "4" { // not the request and its merge
		t.Errorf("%s transitions have the time of an observation", n)
	}
	if got := w.query("SELECT string_agg(DISTINCT source, ' ' ORDER BY source) FROM event WHERE type = 'capacity.observed'"); got != "argocd crossplane gitlab" {
		t.Errorf("the sources are %s", got)
	}

	// Nothing happens for long.
	events := w.events("%")
	for range 20 {
		w.wantSeen("ready observed", "succeeded")
	}
	if got := w.events("%"); got != events {
		t.Errorf("%s events, after %s", got, events)
	}
}

func TestTerraformInPart(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() { w.gitlab.apply = "failed" })
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.kube.edit(func() { delete(w.kube.objects, quotaPath) })
	w.follow()
	w.wantSeen("failed partially_applied", "failed partially_applied")
	pipeline := func(want string) {
		t.Helper()
		if got := w.query("SELECT concat_ws(' ', pipeline_id, pipeline_url) FROM request"); got != want {
			t.Errorf("the pipeline is %s", got)
		}
	}
	pipeline("1 " + w.gitlab.URL + "/root/a2p/-/pipelines/1")
	// The owner runs it again.
	w.gitlab.edit(func() {
		w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: 2, commit: w.gitlab.head, job: "success"})
	})
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantSeen("ready observed", "succeeded")
	pipeline("2 " + w.gitlab.URL + "/root/a2p/-/pipelines/2")
	if a, b := w.events("request.failed"), w.events("request.succeeded"); a != "1" || b != "1" {
		t.Errorf("%s times failed, %s times succeeded", a, b)
	}
}

// The owner merges between two calls of an observation, at each of them.
func TestMergedDuringTheObservation(t *testing.T) {
	for _, action := range []string{capacity.Create, capacity.Change, capacity.Release} {
		for call := 1; ; call++ {
			w := newWorld(t)
			number := 1
			if action == capacity.Create {
				w.want(w.create("alice", 1), 202, "")
			} else {
				w.ready()
				w.follow()
				number = 2
				w.wantSeen("ready observed", "succeeded")
				if action == capacity.Change {
					w.want(w.change("alice", 2), 202, "")
				} else {
					w.want(w.release("alice", 2), 202, "")
				}
			}
			w.exec("UPDATE capacity SET next_observation_at = now()")
			calls := 0
			w.gitlab.set(func(*http.Request) int {
				if calls++; calls == call {
					w.gitlab.merge(number)
					if action == capacity.Release { // and Terraform is quick
						w.kube.remove()
					} else {
						w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
					}
				}
				return 0
			}, nil)
			if _, err := w.server.observeNext(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.gitlab.set(nil, nil)
			if calls < call { // there are no more
				if call < 3 {
					t.Errorf("%s: %d calls", action, calls)
				}
				break
			}
			if got := w.query("SELECT string_agg(status, ' ' ORDER BY created_at) FROM request"); got != map[bool]string{true: "submitted", false: "succeeded submitted"}[number == 1] {
				t.Errorf("%s, call %d: the requests are %s", action, call, got)
			}
			if w.events("capacity.ended") != "0" || strings.Contains(w.phases(), "released") && action != capacity.Release {
				t.Errorf("%s, call %d: %s", action, call, w.phases())
			}
			w.follow()
			switch action {
			case capacity.Create:
				w.wantSeen("ready observed", "succeeded")
			case capacity.Change:
				w.kube.provision(w.id("alice"), "1", "1Gi", "5")
				w.wantSeen("ready observed", "succeeded, succeeded")
			default:
				w.wantSeen("released resources_gone ended", "succeeded, succeeded")
			}
			if n := w.events("desired_state.changed"); n != "0" {
				t.Errorf("%s, call %d: a merge is taken for a change by hand", action, call)
			}
		}
	}
}

// One server is killed, or stands still, in the middle of an observation.
func TestObservedByTheOther(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	second := w.start()
	reached, goOn, done := make(chan bool), make(chan bool), make(chan error)
	first := true
	w.kube.fail(500) // what the first one sees
	w.gitlab.set(nil, func(r *http.Request) int {
		if first && strings.HasSuffix(r.URL.Path, "/merge_requests/1") { // the last call
			first = false
			close(reached)
			<-goOn
		}
		return 0
	})
	go func() { _, err := w.server.observeNext(t.Context()); done <- err }()
	<-reached
	w.kube.fail(0)
	if found, err := second.observeNext(t.Context()); found || err != nil {
		t.Errorf("a second one observes at the same time: %v", err)
	}
	if got := w.query("SELECT (observation_lease_until - now() BETWEEN interval '50 seconds' AND interval '1 minute')::text FROM capacity"); got != "true" {
		t.Error("the lease is not one of a minute")
	}
	w.exec("UPDATE capacity SET observation_lease_until = now()")
	if found, err := second.observeNext(t.Context()); !found || err != nil {
		t.Errorf("the second one does not take over: %v", err)
	}
	events := w.events("%")
	close(goOn)
	if err := <-done; err != nil {
		t.Error(err)
	}
	if got := w.phases(); !strings.HasSuffix(got, "ready observed kubernetes") || strings.Count(got, "ready") != 1 || w.seen() != "ready observed" || w.events("%") != events {
		t.Errorf("what came late counts: %s", got)
	}
}

func TestObservationsWithoutGitLab(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	before, events := w.query("SELECT concat(observation, observed_at) FROM capacity"), w.events("%")
	w.kube.fail(500)
	for _, status := range []int{500, cut, 429, 401} {
		w.gitlab.set(func(*http.Request) int { return status }, nil)
		w.observe()
		if got := w.query("SELECT concat(observation, observed_at) FROM capacity"); got != before || w.events("%") != events || w.seen() != "ready observed" {
			t.Errorf("%d: %s", status, got)
		}
	}
	if got := w.query("SELECT concat(observation_failures, ' ', observation_error) FROM capacity"); got != "4 upstream_refused" {
		t.Errorf("the failures are %s", got)
	}
	if n := len(w.logs.lines(t, "observation")); n != 2 { // one for each reason
		t.Errorf("%d lines in the log", n)
	}
	if got := w.logs.String(); strings.Contains(got, "a body with details") {
		t.Error("the log has the body of an answer")
	}
	w.gitlab.set(nil, nil)
	w.wantSeen("unknown kubernetes_unavailable", "succeeded") // which is an observation
	w.kube.fail(0)
	w.wantSeen("ready observed", "succeeded")
	if n := w.query("SELECT observation_failures::text FROM capacity"); n != "0" {
		t.Errorf("%s failures", n)
	}
}

// Each call of an observation can be the one that fails.
func TestObservationsWithAFailure(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.wantSeen("ready observed", "succeeded, submitted")
	w.gitlab.edit(func() {
		w.gitlab.head++
		w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: 2, commit: w.gitlab.head, job: "failed"})
	})
	before := w.query("SELECT observed_at::text FROM capacity")
	for i, end := range []string{"/raw", "/repository/commits", "/pipelines", "/merge_base", "/jobs", "/merge_requests/2"} {
		w.gitlab.set(on(http.MethodGet, end, 500), nil)
		w.observe()
		if got := w.query("SELECT concat(observed_at, ' ', observation_failures) FROM capacity"); got != fmt.Sprint(before, " ", i+1) {
			t.Errorf("%s: %s", end, got)
		}
	}
}

func TestEndsOfACapacity(t *testing.T) {
	t.Run("rejected", func(t *testing.T) {
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.observe()
		w.state(1, "closed")
		w.follow()
		w.wantSeen("rejected closed_without_merge ended", "rejected")
		w.want(w.create("bob", 2), 202, "")
	})
	t.Run("merge of the release not noticed", func(t *testing.T) {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.want(w.release("alice", 2), 202, "")
		w.gitlab.merge(2)
		w.kube.remove()
		w.wantSeen("released resources_gone", "merged, submitted")
		w.follow()
		w.wantSeen("released resources_gone ended", "superseded, succeeded")
		if n := w.events("capacity.ended"); n != "1" {
			t.Errorf("it ended %s times", n)
		}
		number := w.query("SELECT observation_number::text FROM capacity")
		w.observe()
		if w.query("SELECT observation_number::text FROM capacity") != number {
			t.Error("what has ended is observed")
		}
		w.want(w.create("bob", 3), 202, "")
	})
	t.Run("taken off main by hand", func(t *testing.T) {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.wantSeen("ready observed", "succeeded")
		w.byHand("", "running")
		w.wantSeen("releasing executing", "succeeded")
		w.gitlab.edit(func() { w.gitlab.pipelines[1].job = "success" })
		w.wantSeen("releasing awaiting_provider", "succeeded")
		w.kube.remove()
		w.wantSeen("released resources_gone ended", "succeeded")
		if n := w.events("desired_state.changed"); n != "1" {
			t.Errorf("%s changes by hand", n)
		}
		w.want(w.create("bob", 2), 202, "")
	})
}

// byHand is a commit of the owner on main that gives team-a another file, or takes it off.
func (w *world) byHand(content, job string) {
	w.gitlab.edit(func() {
		g := w.gitlab
		g.head++
		g.last[teamAFile] = g.head
		if g.files[teamAFile] = content; content == "" {
			delete(g.files, teamAFile)
		}
		g.pipelines = append(g.pipelines, fakePipeline{id: len(g.pipelines) + 1, commit: g.head, job: job})
	})
}

func TestChangedByHand(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	for i, pods := range []string{"9", "7"} {
		w.byHand(strings.Replace(w.gitlab.files[teamAFile], `"pods": `+[]string{"5", "9"}[i], `"pods": `+pods, 1), "success")
		if i == 1 { // by way of a merge request of the owner
			w.gitlab.edit(func() {
				w.gitlab.requests = append(w.gitlab.requests, &fakeRequest{number: 9, state: "merged", branch: "mine", author: "owner", sha: sha(w.gitlab.head)})
			})
		}
		w.gitlab.set(on(http.MethodGet, "/merge_requests", 500), nil) // with which one the commit came
		w.wantSeen("ready observed", "succeeded")
		w.gitlab.set(nil, nil)
		w.wantSeen("drifted differs_from_main", "succeeded")
		w.observe()
		if got := w.query("SELECT observation->'parameters'->>'pods' FROM capacity"); got != pods {
			t.Errorf("%s pods", got)
		}
		w.kube.provision(w.id("alice"), "500m", "512Mi", pods)
		w.wantSeen("ready observed", "succeeded")
		if n := w.events("desired_state.changed"); n != fmt.Sprint(i+1) {
			t.Errorf("%s events", n)
		}
	}
	// A request that comes after explains the next commit.
	w.gitlab.edit(func() { w.gitlab.requests = w.gitlab.requests[:1] })
	w.want(w.change("alice", 2), 202, "")
	w.wantSeen("ready observed", "succeeded, submitted")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.wantSeen("ready observed", "succeeded, succeeded")
	if n := w.events("desired_state.changed"); n != "2" {
		t.Errorf("%s events", n)
	}
}

// A file that a2p does not understand, or that is another agent's, makes nothing ready.
func TestFileThatIsNoCapacity(t *testing.T) {
	examples := map[string]string{
		"namespace": small, "gitlab-group": `{"description":"Data team"}`, "cache": `{"memory_mib":64}`, "redis": `{"plan":"small"}`,
		"postgresql": `{"plan":"small"}`, "mysql": `{"plan":"small"}`, "rabbitmq": `{"plan":"small"}`, "kafka": `{"plan":"small"}`,
		"attachment": `{"service":"redis.orders","namespace":"team-b","alias":"cache","rotation":1}`,
	}
	declare(t, ucp.Versions...)
	for _, k := range capacity.Kinds() {
		if k.Declared { // by nobody here
			continue
		}
		w := newWorld(t)
		w.policy("alice", fmt.Sprintf(`{"kinds":{%q:{}}}`, k.Name))
		if k == capacity.Attachment { // what it names, which are of other kinds
			w.owns("alice", "redis", "orders", capacity.Parameters{"plan": "small"})
			w.owns("alice", "namespace", "team-b", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
		}
		w.want(w.send("alice", http.MethodPost, capacities, fmt.Sprintf(`{"kind":%q,"name":"team-a","parameters":%s}`, k.Name, examples[k.Name]), 1), 202, "")
		w.gitlab.merge(1)
		w.follow()
		file := withModule(k.Name).Path("team-a")
		good := w.gitlab.files[file]
		for _, content := range []string{"", "[]", `{"owner":"` + w.id("alice") + `"}`, strings.Replace(good, w.id("alice"), w.id("bob"), 1)} {
			w.gitlab.edit(func() { w.gitlab.files[file] = content })
			w.observe()
			got := w.query("SELECT concat_ws(' ', phase, reason, CASE WHEN ended_at IS NOT NULL THEN 'ended' END) FROM capacity WHERE kind = $1", k.Name)
			if strings.HasPrefix(got, "ready") || strings.HasPrefix(got, "released") ||
				w.query("SELECT r.status FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE c.kind = $1", k.Name) != "merged" ||
				w.query("SELECT concat(observation->>'on_main', observation->>'parameters', observation_failures) FROM capacity WHERE kind = $1", k.Name) != "true0" {
				t.Errorf("%s: %s with %q", k.Name, got, content)
			}
		}
	}
}

// What an observation costs GitLab.
func TestCallsOfAnObservation(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.observe()
	w.want(w.change("alice", 2), 202, "")
	for name, most := range map[string]int{"open": 7, "merged": 7} {
		if name == "merged" {
			w.state(2, "closed")
			w.follow()
		}
		w.gitlab.calls = 0
		w.observe()
		if w.gitlab.calls > most {
			t.Errorf("%s: %d calls", name, w.gitlab.calls)
		}
	}
	if w.gitlab.searches != 0 {
		t.Errorf("%d searches", w.gitlab.searches)
	}

	// The pipelines of the other kinds have no such job, and nobody asks for that twice.
	w.gitlab.edit(func() {
		for range 19 {
			w.gitlab.head++
			w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: len(w.gitlab.pipelines) + 1, commit: w.gitlab.head, job: ""})
		}
	})
	w.observe()
	calls := func(want int, seen, requests string) {
		t.Helper()
		w.gitlab.calls = 0
		w.wantSeen(seen, requests)
		if w.gitlab.calls != want {
			t.Errorf("%s: %d calls, not %d", seen, w.gitlab.calls, want)
		}
	}
	calls(4, "ready observed", "succeeded, rejected")

	// A job that is run again is seen, whatever is known of its pipeline.
	w.kube.remove()
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "failed" })
	calls(5, "failed execution_failed", "succeeded, rejected")
	calls(4, "failed execution_failed", "succeeded, rejected")
	for range 2 { // what runs is asked for each time
		w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "running" })
		calls(5, "provisioning executing", "succeeded, rejected")
	}
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "success" })
	calls(5, "drifted differs_from_main", "succeeded, rejected")
}

// A request that was rejected is opened again, merged and executed, and an observation sees that
// before the follower does. It need not be the latest one.
func TestOpenedAgainAndObservedFirst(t *testing.T) {
	quiet := func(w *world) {
		t.Helper()
		if ended, byHand := w.events("capacity.ended"), w.events("desired_state.changed"); ended != "0" || byHand != "0" {
			t.Errorf("%s ends, %s changes by hand", ended, byHand)
		}
	}
	t.Run("release", func(t *testing.T) {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.wantSeen("ready observed", "succeeded")
		w.want(w.release("alice", 2), 202, "")
		w.state(2, "closed")
		w.follow()
		w.wantSeen("ready observed", "succeeded, rejected")
		w.want(w.change("alice", 3), 202, "")
		w.state(3, "closed")
		w.follow()
		w.state(2, "opened")
		w.gitlab.merge(2)
		w.kube.remove()
		w.wantSeen("released resources_gone", "succeeded, rejected, rejected")
		quiet(w)
		w.follow()
		w.wantSeen("released resources_gone ended", "succeeded, succeeded, rejected")
		w.want(w.create("bob", 4), 202, "")
	})
	t.Run("release, and the name is asked for", func(t *testing.T) {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.want(w.release("alice", 2), 202, "")
		w.state(2, "closed")
		w.follow()
		w.state(2, "opened")
		w.gitlab.merge(2)
		w.kube.remove()
		w.want(w.create("bob", 3), 202, "") // nothing is left, whoever removed it
		w.wantPhase("released resources_gone")
		w.follow()
		w.observe()
		if got := w.query("SELECT status FROM request WHERE action = 'release'"); got != "succeeded" {
			t.Errorf("the release is %s", got)
		}
	})
	t.Run("change", func(t *testing.T) {
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.gitlab.edit(func() { w.gitlab.apply = "running" })
		w.gitlab.merge(1)
		w.follow()
		w.wantSeen("provisioning executing", "merged")
		w.want(w.change("alice", 2), 202, "")
		w.state(2, "closed")
		w.follow()
		w.state(2, "opened")
		w.gitlab.edit(func() { w.gitlab.apply = "failed" })
		w.gitlab.merge(2)
		w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "canceled" })
		w.wantSeen("failed execution_failed", "merged, rejected")
		quiet(w)
		w.follow()
		w.wantSeen("failed execution_failed", "superseded, failed execution_failed")
		quiet(w)
	})
	t.Run("by hand", func(t *testing.T) { // the commit of a release that stays closed
		w := newWorld(t)
		w.ready()
		w.follow()
		w.wantSeen("ready observed", "succeeded")
		w.want(w.release("alice", 2), 202, "")
		w.gitlab.merge(2)
		w.state(2, "closed")
		w.kube.remove()
		w.follow()
		w.wantSeen("released resources_gone ended", "succeeded, rejected")
		if n := w.events("desired_state.changed"); n != "1" {
			t.Errorf("%s changes by hand", n)
		}
	})
}

// GitLab has pushed the merge to main, and does not say yet that it is one.
func TestLockedMergeRequest(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.gitlab.edit(func() {
		w.gitlab.requests[1].state = "locked"
		w.gitlab.requests[1].squash, w.gitlab.requests[1].sha = "", "not told yet"
	})
	w.observe()
	w.gitlab.edit(func() { w.gitlab.requests[1].state, w.gitlab.requests[1].sha = "merged", sha(w.gitlab.head) })
	w.follow()
	w.observe()
	if n := w.events("desired_state.changed"); n != "0" {
		t.Errorf("%s changes by hand", n)
	}
}

// The commit is read, and what is seen after it is that of the next merge.
func TestMergedAfterTheCommitWasRead(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() { w.gitlab.apply = "running" })
	w.gitlab.merge(1)
	w.follow()
	w.wantSeen("provisioning executing", "merged")
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.set(func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/pipelines") && len(w.gitlab.pipelines) == 1 {
			w.gitlab.edit(func() { w.gitlab.apply = "failed" })
			w.gitlab.merge(2)
			w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "canceled" })
		}
		return 0
	}, nil)
	w.wantSeen("failed execution_failed", "merged, submitted")
}

// GitLab gives a merge another commit than the registry has, or the registry has none.
func TestMergeOfAnotherCommit(t *testing.T) {
	for commit, listed := range map[string]bool{"'" + sha(1) + "'": true, "NULL": false} {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.exec("UPDATE request SET merged_sha = " + commit)
		if !listed {
			w.gitlab.edit(func() { w.gitlab.requests[0].sha = "none" })
		}
		w.wantSeen("ready observed", "succeeded")
		if n := w.events("desired_state.changed"); n != "0" {
			t.Errorf("%s: %s changes by hand", commit, n)
		}
	}
}

// What is seen became of what was merged, not of a later request that was not.
func TestEventsAreOfTheMergedRequest(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.gitlab.set(on(http.MethodGet, "/merge_requests", 500), nil) // nobody asks where a known commit came from
	w.wantSeen("ready observed", "succeeded")
	w.gitlab.set(nil, nil)
	w.want(w.change("alice", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.kube.edit(func() { delete(w.kube.objects, quotaPath) })
	w.wantSeen("drifted differs_from_main", "succeeded, rejected")
	w.byHand("", "success")
	w.kube.remove()
	w.wantSeen("released resources_gone ended", "succeeded, rejected")
	if got := w.query("SELECT string_agg(DISTINCT r.action, ' ') FROM event e JOIN request r ON r.id = e.request_id WHERE e.type LIKE 'capacity.%'"); got != "create" {
		t.Errorf("events of the Capacity are of %s", got)
	}
}

// What follows of a merge is not what was seen: the next observation is compared with the last one,
// and so is an answer that is too old.
func TestProjectionIsNoObservation(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.wantSeen("ready observed", "succeeded, submitted")
	w.gitlab.edit(func() { w.gitlab.apply = "pending" })
	w.gitlab.merge(2)
	before := w.query("SELECT (observation->'conditions')::text FROM capacity")
	w.follow()
	if after := w.query("SELECT (observation->'conditions')::text FROM capacity"); after != before {
		t.Errorf("seen was %s, and is now %s", before, after)
	}
	available := func() map[string]any {
		return w.get("alice", teamA).capacity()["conditions"].([]any)[2].(map[string]any)
	}
	if c := available(); c["status"] != "False" || c["reason"] != "awaiting_execution" {
		t.Errorf("after the merge: %v", c)
	}
	w.exec("UPDATE capacity SET observed_at = observed_at - interval '4 minutes'")
	if c := available(); c["status"] != "Unknown" || !strings.Contains(c["message"].(string), "It was True then, with the reason observed") {
		t.Errorf("too old: %v", c)
	}
	last := w.query("SELECT max(id)::text FROM event")
	w.wantSeen("provisioning awaiting_execution", "succeeded, merged")
	if got := w.query("SELECT string_agg(source, ' ' ORDER BY source) FROM event WHERE type = 'capacity.observed' AND id > " + last); got != "gitlab kubernetes" {
		t.Errorf("events of %s", got)
	}
	if got := w.query("SELECT (observation ? 'projected')::text FROM capacity"); got != "false" {
		t.Error("the projection outlives the observation")
	}
}

// Another one has the name, and nobody looked at what is left: nothing is said of that.
func TestPlaceTakenWithoutALook(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("bob", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.want(w.change("alice", 3), 202, "")
	w.state(3, "closed")
	w.follow()
	w.want(w.release("alice", 4), 202, "")
	w.gitlab.edit(func() { w.gitlab.apply = "failed" })
	w.gitlab.merge(4)
	w.follow()
	w.wantPhase("failed release_failed")
	w.state(1, "opened")
	w.follow()
	w.observe()
	w.state(3, "opened") // which changes nothing of that
	w.gitlab.merge(3)
	w.follow()
	w.observe()
	a := w.get("alice", teamA)
	said := ""
	for _, c := range a.capacity()["conditions"].([]any) {
		c := c.(map[string]any)
		said += fmt.Sprint(c["type"], " ", c["status"], " ", c["reason"], " ", c["source"], ", ")
	}
	if a.phase() != "released place_taken" || len(a.capacity()["resources"].([]any)) != 0 || a.capacity()["parameters"].(map[string]any)["pods"] != 5.0 ||
		said != "Accepted False not_on_main gitlab, Applied Unknown place_taken gitlab, Available Unknown place_taken kubernetes, " {
		t.Errorf("alice sees %s", a.raw)
	}
	if got := w.query("SELECT concat(r.status, ' ', c.observation->>'on_main') FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE action = 'release'"); got != "superseded false" {
		t.Errorf("the release is %s", got)
	}
}

func TestPlaceTakenInAnImport(t *testing.T) {
	for _, lost := range []string{"", " WHERE agent_id = '%s'"} { // all, or what is of alice
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.gitlab.merge(1)
		w.follow()
		w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
		w.wantPhase("ready observed")
		w.byHand("", "success")
		w.kube.remove()
		w.want(w.create("bob", 2), 202, "")
		w.gitlab.merge(2)
		w.follow()
		if lost != "" {
			lost = fmt.Sprintf(lost, w.id("alice"))
		}
		storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request"+lost+"; DELETE FROM capacity"+lost)
		w.taken()
		w.observe()
		if got := w.query("SELECT concat_ws(' ', r.status, c.phase, c.reason, c.ended_at IS NULL) FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE r.merge_request = 1"); got != "merged released place_taken f" {
			t.Errorf("lost%s: %s", lost, got)
		}
		if got := w.listed("bob"); got != "team-a" {
			t.Errorf("lost%s: bob has %q", lost, got)
		}
	}
}

// The name was released, and the import finds that the file on main is another's.
func TestImportEndsAnother(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.observe() // his file is on main
	w.want(w.release("bob", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	lost := " WHERE agent_id = '" + w.id("alice") + "'"
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request"+lost+"; DELETE FROM capacity"+lost)
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.taken()
	w.observe()
	if got := w.query("SELECT concat_ws(' ', r.status, c.phase, c.reason, c.ended_at IS NULL, c.observation->>'on_main') FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE r.merge_request = 3"); got != "merged released place_taken f false" {
		t.Errorf("bob's release: %s", got)
	}
	w.wantPhase("ready observed")
}

// One that was refused is known to have left nothing.
func TestImportOfARejectedCreation(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	forget(w)
	w.taken()
	w.observe()
	w.wantPhase("rejected closed_without_merge")
}

// An import notices a merge as the follower does.
func TestImportedMergeIsNotReady(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.wantPhase("ready observed")
	w.gitlab.merge(2)
	unseen := func(why string) {
		t.Helper()
		w.taken()
		if a := w.get("alice", teamA); a.capacity()["change"].(map[string]any)["state"] != "merged" || a.phase() != "provisioning awaiting_execution" {
			t.Errorf("%s: %s", why, a.raw)
		}
	}
	unseen("a known request")
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.wantPhase("ready observed")
	w.want(w.send("alice", http.MethodPut, teamA, strings.Replace(bigger, "1024", "2048", 1), 3), 202, "")
	w.gitlab.merge(3)
	w.wantPhase("drifted differs_from_main")
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request WHERE merge_request = 3")
	w.exec("UPDATE capacity SET phase = 'ready', reason = 'observed', observation = jsonb_set(observation, '{parameters,memory_mib}', '1024')")
	unseen("an unknown one")
}

// Kubernetes takes connections and answers nothing: each call would cost 10 seconds.
func TestSilentKubernetesIsAskedOnce(t *testing.T) {
	for _, tt := range []struct{ status, calls int }{{503, 1}, {403, 3}} {
		w := newWorld(t)
		w.ready()
		w.follow()
		w.wantSeen("ready observed", "succeeded")
		w.kube.fail(tt.status)
		w.kube.edit(func() { w.kube.calls = 0 })
		w.wantSeen("unknown kubernetes_unavailable", "succeeded")
		if w.kube.calls != tt.calls {
			t.Errorf("%d: %d calls", tt.status, w.kube.calls)
		}
		if got := w.query("SELECT string_agg(r->>'state', ' ') FROM capacity, jsonb_array_elements(observation->'resources') r"); got != "unknown unknown unknown" {
			t.Errorf("%d: the resources are %s", tt.status, got)
		}
	}
	w := newGroupWorld(t) // Kubernetes knows its execution too
	w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.kube.fail(503)
	w.kube.edit(func() { w.kube.calls = 0 })
	w.wantSeen("unknown kubernetes_unavailable", "merged")
	if w.kube.calls != 1 {
		t.Errorf("a group: %d calls", w.kube.calls)
	}
}

// GitLab answers 404 for all of a project that the token may not see any more. That is no look at it.
func TestProjectOutOfSight(t *testing.T) {
	hidden := func(w *world) {
		t.Helper()
		before := w.query("SELECT concat(observed_at, ' ', phase) FROM capacity")
		w.gitlab.set(func(*http.Request) int { return 404 }, nil)
		w.observe()
		w.gitlab.set(nil, nil)
		if after := w.query("SELECT concat(observed_at, ' ', phase) FROM capacity"); after != before || w.query("SELECT observation_error FROM capacity") != "upstream_refused" {
			t.Errorf("before %s, after %s", before, after)
		}
	}
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, commitCall, 503), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	hidden(w) // there is no merge request to look at
	w.expire()
	w.server.deliverNext(t.Context())
	w.wantSeen("requested awaiting_merge", "submitted")
	hidden(w)
	// A project that was made again has neither, and answers.
	w.gitlab.edit(func() { w.gitlab.requests = nil })
	before := w.query("SELECT observed_at::text FROM capacity")
	w.wantSeen("requested awaiting_merge", "submitted")
	if w.query("SELECT observed_at::text FROM capacity") == before {
		t.Error("it is not observed")
	}
}

// A module that panics whenever it is asked for evidence.
type broken struct{ runplane.Module }

func (broken) Observe(context.Context, runplane.Look) (runplane.Evidence, error) {
	panic("a fault of the module")
}

func panicking(t *testing.T) *runplane.Registry {
	var all []runplane.Module
	for _, kind := range []string{"namespace", "gitlab-group", "cache"} { // one of each module
		all = append(all, broken{ofTheCode().For(kind)})
	}
	r, err := runplane.NewRegistry(capacity.Kinds(), nil, nil, all...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Whoever took a Capacity off the list of those that are due does not stop the others.
func TestObserverPanics(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	whole := w.server.modules
	w.server.modules = panicking(t)
	w.gitlab.merge(1)
	if found, err := w.server.observeNext(t.Context()); err == nil || found {
		t.Errorf("%v, %v", found, err)
	}
	w.server.modules = whole
	w.observe()
	if got := w.seen(); got != "drifted differs_from_main" {
		t.Errorf("the phase is %s", got)
	}
}

func TestStopDoesNotCutAnObservation(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	ctx, stop := context.WithCancel(t.Context())
	w.gitlab.set(func(*http.Request) int { stop(); return 0 }, nil)
	if found, err := w.server.observeNext(ctx); !found || err != nil || ctx.Err() == nil {
		t.Errorf("%v, %v", found, err)
	}
	if got := w.seen(); got != "ready observed" {
		t.Errorf("the phase is %s", got)
	}
}

// The merge is recorded, and no observation has got through since: an agent that waits for its new
// parameters must not take the state of before for them.
func TestMergedNotObservedYet(t *testing.T) {
	w := newWorld(t)
	noticed := func(phase, state string, onMain bool, cpu float64) {
		t.Helper()
		w.gitlab.set(nil, nil)
		w.follow()
		w.gitlab.set(func(*http.Request) int { return 502 }, nil)
		w.wantPhase(phase)
		a := w.get("alice", teamA).capacity()
		c := a["conditions"].([]any)[0].(map[string]any)
		if a["change"].(map[string]any)["state"] != state || a["parameters"].(map[string]any)["cpu_millicores"] != cpu || (c["status"] == "True") != onMain {
			t.Errorf("after the merge: %v", a)
		}
		if got := w.listed("alice"); (got == "team-a") != (phase != "released resources_gone") {
			t.Errorf("alice lists %q", got)
		}
	}
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	noticed("provisioning awaiting_execution", "merged", true, 500)
	w.gitlab.set(nil, nil)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")

	w.want(w.change("alice", 2), 202, "")
	w.wantPhase("ready observed")
	before := w.query("SELECT concat(observed_at, observation->'resources', observation->'parameters') FROM capacity")
	w.gitlab.merge(2)
	noticed("provisioning awaiting_execution", "merged", true, 500)
	if after := w.query("SELECT concat(observed_at, observation->'resources', observation->'parameters') FROM capacity"); after != before {
		t.Errorf("what was seen is %s, before %s", after, before)
	}
	w.gitlab.set(nil, nil)
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.wantPhase("ready observed")

	w.want(w.release("alice", 3), 202, "")
	w.gitlab.merge(3)
	noticed("releasing awaiting_execution", "merged", false, 1000)
	if got, want := w.phases(), "requested awaiting_merge gitlab, provisioning awaiting_execution gitlab, ready observed kubernetes, "+
		"provisioning awaiting_execution gitlab, ready observed kubernetes, releasing awaiting_execution gitlab"; got != want {
		t.Errorf("the transitions are %s", got)
	}
	if got := w.query("SELECT status FROM request WHERE action = 'release'"); got != "merged" {
		t.Errorf("the release is %s", got)
	}
}

// An observation saw the merge before the follower did: nothing goes back.
func TestObservedBeforeTheMergeWasNoticed(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	for n, resources := range []func(){
		func() { w.kube.provision(w.id("alice"), "500m", "512Mi", "5") },
		func() { w.kube.provision(w.id("alice"), "1", "1Gi", "5") },
		w.kube.remove,
	} {
		w.gitlab.merge(n + 1)
		resources()
		w.observe()
		phases := w.phases()
		w.follow()
		if got := w.phases(); got != phases {
			t.Errorf("merge %d: %s, before it was noticed %s", n+1, got, phases)
		}
		w.observe()
		switch n {
		case 0:
			w.want(w.change("alice", 2), 202, "")
		case 1:
			w.want(w.release("alice", 3), 202, "")
		}
	}
	if got := w.seen(); got != "released resources_gone ended" {
		t.Errorf("in the end it is %s", got)
	}
}

// What was never observed stays so, whoever notices the merge.
func TestMergeOfTheNeverObserved(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	forget(w)
	w.taken()
	w.gitlab.merge(1)
	w.follow()
	if got := w.seen(); got != "unknown not_observed" {
		t.Errorf("the phase is %s", got)
	}
}

// The last commit of the file came with a request of the next owner of the name, which has ended since.
func TestEndsAfterTheNextOwner(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.want(w.release("alice", 3), 202, "")
	w.gitlab.merge(3)
	w.kube.remove()
	w.follow()
	w.wantSeen("released resources_gone ended", "superseded, rejected, succeeded")
	w.want(w.create("bob", 4), 202, "")
	w.gitlab.merge(4)
	w.follow()
	w.kube.provision(w.id("bob"), "500m", "512Mi", "5")
	w.observe()
	w.want(w.release("bob", 5), 202, "")
	w.gitlab.merge(5)
	w.kube.remove()
	w.follow()
	w.observe()
	if n := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NULL"); n != "0" {
		t.Fatalf("%s live", n)
	}
	w.state(2, "opened") // the owner opens alice's former change again, and closes it
	w.follow()
	w.observe()
	w.state(2, "closed")
	w.follow()
	for range 5 {
		w.follow()
		w.observe()
	}
	if n := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NULL"); n != "0" {
		t.Errorf("alice's Capacity lives for ever: %s", w.query("SELECT concat_ws(' ', phase, reason) FROM capacity WHERE ended_at IS NULL"))
	}
}

// What an ended Capacity shows is its end, also before somebody looks.
func TestEndedShowsItsEnd(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	w.byHand("", "success")
	w.kube.remove()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.set(func(*http.Request) int { return 502 }, nil) // GitLab is away from now on
	w.observe()
	w.exec("UPDATE capacity SET observed_at = observed_at - interval '1 hour', ended_at = ended_at - interval '1 hour' WHERE ended_at IS NOT NULL")
	if a := w.get("alice", teamA); a.phase() != "released resources_gone" {
		t.Errorf("alice's Capacity has ended, and she reads: %s", a.raw)
	}
	w.gitlab.set(nil, nil)
	if a := w.release("alice", 9); a.code() != "already_released" {
		t.Errorf("a release: %s", a.raw)
	}
}

// A creation that was never merged was not released.
func TestImportOverACreation(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	lost := " WHERE agent_id = '" + w.id("bob") + "'"
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request"+lost+"; DELETE FROM capacity"+lost)
	w.state(1, "opened")
	w.follow()
	w.wantPhase("requested awaiting_merge")
	w.state(2, "opened")
	w.exec("UPDATE capacity SET created_at = '2026-12-24T09:30:00Z'")
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; UPDATE request SET created_at = '2026-12-24T09:30:00Z'")
	taken := w.taken()
	w.observe()
	if got := w.get("alice", teamA); got.phase() != "rejected closed_without_merge" {
		t.Errorf("alice's creation was never merged: %s (left %q)", got.raw, taken.Left)
	}
}

// One event for each commit by hand, also when the Capacity lives again.
func TestOneEventForACommitByHand(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	w.byHand("", "success")
	w.kube.remove()
	w.wantSeen("released resources_gone ended", "succeeded")
	w.want(w.create("bob", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.observe()
	if n := w.events("desired_state.changed"); n != "1" {
		t.Errorf("%s events for one commit", n)
	}
	if strings.Contains(w.query("SELECT coalesce(string_agg(phase, ' '), '') FROM capacity WHERE ended_at IS NULL"), "released") {
		t.Error("released and living")
	}
}

// The merge request of bob for team-b also has a commit that changes the file of team-a.
func TestCommitWithTheRequestOfAnotherName(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(createA, "team-a", "team-b", 1), 2), 202, "")
	w.gitlab.merge(2)
	w.gitlab.edit(func() {
		w.gitlab.last[teamAFile] = w.gitlab.head
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], `"pods": 5`, `"pods": 9`, 1)
	})
	w.follow()
	w.observe()
	w.observe()
	if n := w.query("SELECT count(*)::text FROM event e JOIN capacity c ON c.uid = e.capacity_uid WHERE c.name = 'team-a' AND type = 'desired_state.changed'"); n != "1" {
		t.Errorf("%s events say that the file of team-a changed without a request for it", n)
	}
}

// The database fails while the observer asks it which request brought a commit.
func TestDatabaseFailsInALook(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantSeen("ready observed", "succeeded")
	w.byHand("", "success")
	w.gitlab.set(func(r *http.Request) int {
		if strings.Contains(r.URL.Path, "/repository/commits/") && strings.HasSuffix(r.URL.Path, "/merge_requests") {
			storetest.Exec(t, w.database.URL, "REVOKE SELECT ON request FROM a2p_server")
		}
		return 0
	}, nil)
	w.exec("UPDATE capacity SET next_observation_at = now()")
	_, _ = w.server.observeNext(t.Context())
	if got := w.query("SELECT coalesce(observation_error, '') FROM capacity"); got != "upstream_unavailable" {
		t.Errorf("the database failed, recorded %q", got)
	}
}

// madeModule has an engine that says when it made what a Capacity keeps.
type madeModule struct {
	runplane.Module
	at *string
}

func (m madeModule) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	e, err := m.Module.Observe(ctx, l)
	e.Made = *m.at
	return e, err
}

// What somebody removed and the engine made again is ready, and empty: the agent is told until its next change.
func TestMadeAgain(t *testing.T) {
	made := "2026-12-29T04:57:06Z"
	added = append(added, func(project *gitlab.Project, cluster *kube.Client) runplane.Module {
		return madeModule{terraform.New(project, cluster), &made}
	})
	t.Cleanup(func() { added = nil })
	w := newWorld(t)
	w.ready()
	w.follow()
	look := func(what, recreated string, told bool) {
		t.Helper()
		w.wantPhase("ready observed")
		w.observe() // it is not said twice
		if n := w.query("SELECT count(*)::text FROM event WHERE type = 'capacity.observed' AND data->>'recreated' = 'true'"); n != recreated {
			t.Errorf("%s: %s events, want %s", what, n, recreated)
		}
		message := w.get("alice", teamA).capacity()["conditions"].([]any)[2].(map[string]any)["message"].(string)
		if strings.Contains(message, "made again") != told {
			t.Errorf("%s: %s", what, message)
		}
	}
	look("at first", "0", false)
	made = ""
	look("while it does not say", "0", false)
	made = "2026-12-29T04:57:06Z"
	look("the same", "0", false)
	made = "2026-12-29T09:00:00Z"
	look("another one", "1", true)
	if history := fmt.Sprint(w.get("alice", teamA+"/history").body); !strings.Contains(history, "It was made again (2026-12-29T09:00:00Z)") {
		t.Errorf("not in the history: %s", history)
	}
	made = ""
	look("then nothing", "1", true)
	made = "2026-12-29T09:00:00Z"
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	look("after a change", "1", false)
}
