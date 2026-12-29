package server

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

func TestKinds(t *testing.T) {
	w := newWorld(t)
	maximum := func(agent string) any {
		a := w.get(agent, "/v1/kinds")
		w.want(a, 200, "")
		k := a.body["kinds"].([]any)[0].(map[string]any)
		if k["kind"] != "namespace" || k["provisioner"] != "terraform" || len(k["parameters"].([]any)) != 3 {
			t.Errorf("%s", a.raw)
		}
		return k["parameters"].([]any)[0].(map[string]any)["maximum"]
	}
	if a, b := maximum("alice"), maximum("bob"); a != 1000.0 || b != 4000.0 {
		t.Errorf("alice may have %v and bob %v", a, b)
	}
	w.policy("alice", `{"kinds":{"namespace":{"max":{"cpu_millicores":9000}}}}`)
	if a := maximum("alice"); a != 4000.0 {
		t.Errorf("a policy above the limit of the kind is announced: %v", a)
	}
	w.policy("alice", otherKind)
	if a := w.get("alice", "/v1/kinds"); len(a.body["kinds"].([]any)) != 1 || strings.Contains(a.raw, `"kind":"namespace"`) {
		t.Errorf("a kind that is not allowed is listed: %s", a.raw)
	}
	if w.gitlab.calls != 0 {
		t.Error("the kinds were read from GitLab")
	}
}

// The life of a Capacity, seen by its owner and by another agent.
func TestLifecycle(t *testing.T) {
	w := newWorld(t)
	w.want(w.get("alice", teamA), 200, "not_found")

	a := w.create("alice", 1)
	w.want(a, 202, "")
	receipt := a.body["receipt"].(map[string]any)
	if receipt["id"] != "namespace.team-a" || receipt["action"] != "create" || a.header.Get("Location") != teamA ||
		!strings.Contains(receipt["message"].(string), "Nothing is provisioned") ||
		!reflect.DeepEqual(receipt["parameters"], map[string]any{"cpu_millicores": 500.0, "memory_mib": 512.0, "pods": 5.0}) ||
		!reflect.DeepEqual(receipt["change"], map[string]any{"number": 1.0, "url": w.gitlab.URL + "/root/a2p/-/merge_requests/1", "submitted_at": "2026-12-24T10:01:00Z"}) {
		t.Errorf("receipt: %s", a.raw)
	}
	kube := w.kube.calls
	w.wantPhase("requested awaiting_merge")
	if w.kube.calls != kube {
		t.Error("resources were looked for before anything was accepted")
	}
	got := w.get("alice", teamA).capacity()
	if got["owner"] != "alice" || got["parameters"].(map[string]any)["pods"] != 5.0 || got["provisioner"] != "terraform" {
		t.Errorf("requested: %v", got)
	}
	if c := got["change"].(map[string]any); c["state"] != "open" || c["mergeability"] != "mergeable" || c["plan"] != "passed" || c["merged_at"] != nil {
		t.Errorf("open change: %v", c)
	}
	w.want(w.get("bob", teamA), 200, "not_found")

	w.gitlab.edit(func() { w.gitlab.apply = "pending" })
	w.gitlab.merge(1)
	w.follow()
	w.wantPhase("provisioning awaiting_execution")
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "running" })
	w.wantPhase("provisioning executing")
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "success" })
	w.wantPhase("drifted differs_from_main") // nothing exists, whatever the pipeline says
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	got = w.get("alice", teamA).capacity()
	if c := got["change"].(map[string]any); c["state"] != "merged" || c["merged_at"] != "2026-12-24T10:02:00Z" || c["mergeability"] != nil {
		t.Errorf("merged change: %v", c)
	}
	sources := ""
	for _, c := range got["conditions"].([]any) {
		c := c.(map[string]any)
		sources += fmt.Sprint(c["type"], c["status"], c["source"], " ")
	}
	if sources != "AcceptedTruegitlab AppliedTruegitlab AvailableTruekubernetes " {
		t.Errorf("conditions: %s", sources)
	}
	w.want(w.get("bob", teamA), 200, "not_found")

	w.want(w.change("alice", 2), 202, "")
	w.wantPhase("ready observed")
	got = w.get("alice", teamA).capacity()
	if got["parameters"].(map[string]any)["cpu_millicores"] != 500.0 || got["change"].(map[string]any)["action"] != "change" {
		t.Errorf("an open change is taken for the state of main: %v", got)
	}
	w.gitlab.edit(func() { w.gitlab.apply = "running" })
	w.gitlab.merge(2)
	w.wantPhase("provisioning executing")
	w.gitlab.edit(func() { w.gitlab.pipelines[1].job = "success" })
	w.kube.provision(w.id("alice"), "1", "1Gi", "5") // as Kubernetes writes them
	w.wantPhase("ready observed")

	w.want(w.release("alice", 3), 202, "")
	w.wantPhase("ready observed")
	w.gitlab.edit(func() { w.gitlab.apply = "pending" })
	w.gitlab.merge(3)
	w.wantPhase("releasing awaiting_execution")
	w.gitlab.edit(func() { w.gitlab.pipelines[2].job = "success" })
	w.kube.edit(func() { w.kube.objects[namespacePath] = `{"status":{"phase":"Terminating"}}` })
	w.wantPhase("releasing awaiting_provider")
	w.kube.remove()
	w.wantPhase("released resources_gone")
	got = w.get("alice", teamA).capacity()
	if got["parameters"].(map[string]any)["cpu_millicores"] != 1000.0 {
		t.Errorf("released: %v", got)
	}

	w.want(w.create("bob", 4), 202, "")
	if a := w.get("bob", teamA); a.phase() != "requested awaiting_merge" || a.capacity()["owner"] != "bob" {
		t.Errorf("the next owner: %s", a.raw)
	}
	// Until she asks for the name again, alice sees how hers ended.
	if a := w.get("alice", teamA); a.phase() != "released resources_gone" || a.capacity()["owner"] != "alice" {
		t.Errorf("the former owner: %s", a.raw)
	}
	w.want(w.change("alice", 5), 200, "already_released")
}

func TestRejected(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.wantPhase("rejected closed_without_merge")
	w.want(w.create("alice", 2), 202, "")
	if len(w.gitlab.branches) != 2 {
		t.Errorf("branches: %v", w.gitlab.branches)
	}
	w.wantPhase("requested awaiting_merge")
}

// How a namespace that was ready can go wrong, and what is said of it.
func TestEvidence(t *testing.T) {
	object := func(path, content string) func(*world) {
		return func(w *world) {
			w.kube.edit(func() {
				if delete(w.kube.objects, path); content != "" {
					w.kube.objects[path] = strings.ReplaceAll(content, "ALICE", w.id("alice"))
				}
			})
		}
	}
	job := func(status string) func(*world) {
		return func(w *world) { w.gitlab.edit(func() { w.gitlab.pipelines[0].job = status }) }
	}
	later := func(statuses ...string) func(*world) {
		return func(w *world) {
			w.gitlab.edit(func() {
				for _, status := range statuses {
					w.gitlab.head++
					w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: len(w.gitlab.pipelines) + 1, commit: w.gitlab.head, job: status})
				}
			})
		}
	}
	gone := func(w *world) { w.kube.remove() }
	many := func(status string) []string {
		return strings.Split(strings.TrimSuffix(strings.Repeat(status+",", 20), ","), ",")
	}
	for _, tt := range []struct {
		name   string
		do     []func(*world)
		phase  string
		states string // of the namespace, its quota and its limits
	}{
		{"quota raised by hand", []func(*world){object(quotaPath, `{"spec":{"hard":{"requests.cpu":"2","requests.memory":"512Mi","limits.memory":"512Mi","pods":"5"}}}`)}, "drifted differs_from_main", "matching different matching"},
		{"quota with one more limit", []func(*world){object(quotaPath, `{"spec":{"hard":{"requests.cpu":"0.5","requests.memory":"512Mi","limits.memory":"512Mi","pods":"5","secrets":"1"}}}`)}, "drifted differs_from_main", "matching different matching"},
		{"the same quantities", []func(*world){object(quotaPath, `{"spec":{"hard":{"requests.cpu":"0.5","requests.memory":"536870912","limits.memory":"0.5Gi","pods":"5"}}}`)}, "ready observed", "matching matching matching"},
		{"namespace of another owner", []func(*world){object(namespacePath, `{"metadata":{"labels":{"app.kubernetes.io/managed-by":"terraform"},"annotations":{"a2p.chussenot.github.io/owner":"bob"}},"status":{"phase":"Active"}}`)}, "drifted differs_from_main", "different matching matching"},
		{"namespace without the label", []func(*world){object(namespacePath, `{"metadata":{"annotations":{"a2p.chussenot.github.io/owner":"ALICE"}},"status":{"phase":"Active"}}`)}, "drifted differs_from_main", "different matching matching"},
		{"limits deleted", []func(*world){object(limitsPath, "")}, "drifted differs_from_main", "matching matching absent"},
		{"everything deleted", []func(*world){gone}, "drifted differs_from_main", "absent absent absent"},
		{"apply stopped half way", []func(*world){job("failed"), object(quotaPath, ""), object(limitsPath, "")}, "failed partially_applied", "matching absent absent"},
		{"apply failed", []func(*world){job("failed"), gone}, "failed execution_failed", "absent absent absent"},
		{"apply canceled", []func(*world){job("canceled"), gone}, "failed execution_canceled", "absent absent absent"},
		{"apply manual", []func(*world){job("manual"), gone}, "provisioning awaiting_execution", "absent absent absent"},
		{"no pipeline", []func(*world){func(w *world) { w.gitlab.edit(func() { w.gitlab.pipelines = nil }) }, gone}, "provisioning awaiting_execution", "absent absent absent"},
		{"later pipeline of another", []func(*world){later("failed", "pending"), gone}, "drifted differs_from_main", "absent absent absent"},
		{"later pipeline without the job", []func(*world){job("running"), later("", ""), gone}, "provisioning executing", "absent absent absent"},
		{"failed, then a later success", []func(*world){job("failed"), later("success", "running")}, "ready observed", "matching matching matching"},
		{"canceled, the one before still runs", []func(*world){job("running"), later("canceled"), gone}, "provisioning executing", "absent absent absent"},
		{"waits, the one before still runs", []func(*world){job("canceling"), later("pending"), gone}, "provisioning executing", "absent absent absent"},
		{"failed, the one before still waits", []func(*world){job("pending"), later("failed"), gone}, "provisioning awaiting_execution", "absent absent absent"},
		{"of those that ended, the newest", []func(*world){job("failed"), later("skipped"), gone}, "failed execution_canceled", "absent absent absent"},
		{"the newest decides", []func(*world){job("failed"), later("running"), gone}, "provisioning executing", "absent absent absent"},
		{"twenty failures", []func(*world){later(many("failed")...), gone}, "unknown execution_unknown", "absent absent absent"},
		{"twenty failures, all matches", []func(*world){later(many("failed")...)}, "ready observed", "matching matching matching"},
		{"Kubernetes is down", []func(*world){func(w *world) { w.kube.fail(500) }}, "unknown kubernetes_unavailable", "unknown unknown unknown"},
		{"Kubernetes refuses", []func(*world){func(w *world) { w.kube.fail(403) }}, "unknown kubernetes_unavailable", "unknown unknown unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.ready()
			for _, do := range tt.do {
				do(w)
			}
			w.observe()
			a := w.get("alice", teamA)
			if a.phase() != tt.phase {
				t.Fatalf("phase %q: %s", a.phase(), a.raw)
			}
			w.observed(t, a)
			var states []string
			for _, r := range a.capacity()["resources"].([]any) {
				states = append(states, r.(map[string]any)["state"].(string))
			}
			if got := strings.Join(states, " "); got != tt.states {
				t.Errorf("resources %q, want %q", got, tt.states)
			}
			if a.capacity()["parameters"].(map[string]any)["pods"] != 5.0 {
				t.Error("the desired state is lost")
			}
		})
	}
}

// Two commits that came back through one merge commit are not in the list of git.
func TestHistoryHiddenByAMerge(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.edit(func() { w.kube.objects[namespacePath] = `{"status":{"phase":"Terminating"}}` }) // else it ends
	w.wantPhase("releasing awaiting_provider")
	w.gitlab.edit(func() { delete(w.gitlab.last, "terraform/platform/capacity/team-a.json") })
	w.wantPhase("releasing awaiting_provider")
	// The merge is squashed: the head of the branch is not on main.
	w.gitlab.edit(func() {
		w.gitlab.requests[1].squash, w.gitlab.requests[1].sha = w.gitlab.requests[1].sha, sha(99)
	})
	w.wantPhase("releasing awaiting_provider")
	// An older commit is listed: the merged change is the later one.
	w.gitlab.edit(func() {
		w.gitlab.last["terraform/platform/capacity/team-a.json"] = 1
		w.gitlab.pipelines[1].job = "pending"
	})
	w.wantPhase("releasing awaiting_execution")
}

func TestGitLabBuiltAgain(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.gitlab.edit(func() { w.gitlab.requests = nil })
	w.wantPhase("ready observed")
	if c := w.get("alice", teamA).capacity()["change"].(map[string]any); c["state"] != "merged" || c["plan"] != "none" { // the registry remembers
		t.Errorf("the change is %v", c)
	}
	// A commit of the former GitLab is unknown to this one.
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.edit(func() {
		w.gitlab.requests[0].state, w.gitlab.requests[0].sha = "merged", sha(99)
	})
	w.wantPhase("ready observed")
}

func TestChangeReport(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	for status, want := range map[string]string{
		"mergeable": "mergeable", "need_rebase": "needs_rebase", "conflict": "conflict",
		"unchecked": "checking", "checking": "checking", "ci_must_pass": "blocked", "draft_status": "blocked",
	} {
		w.gitlab.edit(func() { w.gitlab.requests[0].mergeStatus = status })
		w.observe()
		if c := w.get("alice", teamA).capacity()["change"].(map[string]any); c["mergeability"] != want {
			t.Errorf("%s: %v", status, c["mergeability"])
		}
	}
	for status, want := range map[string]string{
		"": "none", "skipped": "none", "success": "passed", "failed": "failed", "canceled": "failed", "running": "running", "created": "running",
	} {
		w.gitlab.edit(func() { w.gitlab.requests[0].plan = status })
		w.observe()
		a := w.get("alice", teamA)
		if c := a.capacity()["change"].(map[string]any); c["plan"] != want || a.phase() != "requested awaiting_merge" {
			t.Errorf("%s: %v, %s", status, c["plan"], a.phase())
		}
	}
	// A change that is refused leaves the Capacity as it was.
	w = newWorld(t)
	w.ready()
	w.want(w.change("alice", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.observe()
	got := w.get("alice", teamA)
	if got.phase() != "ready observed" || got.capacity()["change"].(map[string]any)["state"] != "closed" || got.capacity()["parameters"].(map[string]any)["cpu_millicores"] != 500.0 {
		t.Errorf("refused change: %s", got.raw)
	}
}

func TestList(t *testing.T) {
	w := newWorld(t)
	if a := w.get("alice", capacities); a.status != 200 || len(a.body["capacities"].([]any)) != 0 {
		t.Errorf("an empty list: %s", a.raw)
	}
	w.ready()
	w.want(send(w.server, requestOf("alice", http.MethodPost, capacities, strings.Replace(createA, "team-a", "open", 1), key(2))), 202, "")
	w.want(send(w.server, requestOf("bob", http.MethodPost, capacities, strings.Replace(createA, "team-a", "his", 1), key(3))), 202, "")
	w.gitlab.merge(3)
	w.gitlab.edit(func() {
		w.gitlab.files["terraform/platform/capacity/broken.json"] = `{"owner": "alice"}`
		w.gitlab.files["terraform/platform/capacity/Not_a_name.json"] = `{}`
	})
	kube := w.kube.calls
	a := w.get("alice", capacities)
	var list []string
	for _, c := range a.body["capacities"].([]any) {
		c := c.(map[string]any)
		list = append(list, fmt.Sprint(c["id"], " ", c["on_main"], " ", len(c), " ", c["parameters"].(map[string]any)["pods"]))
	}
	if !reflect.DeepEqual(list, []string{"namespace.open false 5 5", "namespace.team-a true 5 5"}) {
		t.Errorf("list: %q", list)
	}
	if w.kube.calls != kube {
		t.Error("a list reads resources")
	}
	w.want(w.get("alice", capacities+"/namespace.broken"), 200, "not_found")
}

// Reads are answered from the registry, whatever GitLab and Kubernetes do, and cost them nothing.
func TestReadsAskNobody(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.want(w.send("bob", http.MethodPost, capacities, with("his", small), 1), 202, "")
	gitlab, kube := w.gitlab.calls, w.kube.calls
	first, list := w.get("alice", teamA), w.get("alice", capacities)
	w.want(first, 200, "")
	w.want(list, 200, "")
	w.gitlab.set(func(*http.Request) int { return cut }, nil)
	w.kube.fail(500)
	for range 98 {
		if a := w.get("alice", teamA); a.raw != first.raw {
			t.Fatalf("got %s, before %s", a.raw, first.raw)
		}
		if a := w.get("alice", capacities); a.raw != list.raw {
			t.Fatalf("got %s, before %s", a.raw, list.raw)
		}
	}
	w.want(w.get("bob", teamA), 200, "not_found")
	if a := w.listed("bob"); a != "his" {
		t.Errorf("bob lists %q", a)
	}
	if w.gitlab.calls != gitlab || w.kube.calls != kube {
		t.Errorf("200 reads made %d calls to GitLab and %d to Kubernetes", w.gitlab.calls-gitlab, w.kube.calls-kube)
	}
	for _, id := range []string{"other.team-a", "namespace.Team", "namespace", "namespace.a%2Fb"} {
		w.want(w.get("alice", capacities+"/"+id), 200, "not_found")
	}
}

// datedModule is Terraform, when it read all that it knows in what somebody wrote down at a time.
type datedModule struct {
	runplane.Module
	at *time.Time
}

func (m datedModule) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	e, err := m.Module.Observe(ctx, l)
	e.At = *m.at
	return e, err
}

// What an engine wrote down counts as long as the placement allows, and an answer says how old it is.
func TestDatedEvidence(t *testing.T) {
	var at time.Time
	added = append(added, func(project *gitlab.Project, cluster *kube.Client) runplane.Module {
		return datedModule{terraform.New(project, cluster), &at}
	})
	t.Cleanup(func() { added = nil })
	w := newWorld(t)
	token := w.reader("backstage")
	w.ready()
	w.follow()
	ago := func(age time.Duration, phase string) {
		t.Helper()
		at = time.Now().Add(-age)
		w.wantPhase(phase)
		said := w.get("alice", teamA).capacity()["observed_at"]
		if want := timestamp(at); said != want || w.entry(token, "namespace.team-a")["observed_at"] != want {
			t.Errorf("%v: the owner reads %v and the catalog %v, want %s", age, said, w.entry(token, "namespace.team-a")["observed_at"], want)
		}
	}
	ago(3*time.Hour, "ready observed")
	ago(27*time.Hour, "unknown evidence_stale")
	c := w.get("alice", teamA).capacity()["conditions"].([]any)
	if first, last := c[0].(map[string]any), c[2].(map[string]any); first["status"] != "True" || last["status"] != "Unknown" ||
		!strings.Contains(last["message"].(string), "It was True then: ") || strings.Contains(last["message"].(string), "observed") {
		t.Errorf("conditions: %v", c)
	}
	ago(3*time.Hour, "ready observed")

	// Another age is allowed, from the next start on.
	w.offers(`{"name":"local","provider":"kubernetes","environment":"development","evidence_max_age":"48h"}`, "")
	ago(27*time.Hour, "ready observed")
	ago(49*time.Hour, "unknown evidence_stale")

	// It proves no end either.
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.kube.remove()
	w.follow()
	ago(49*time.Hour, "unknown evidence_stale")
	if n := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NULL"); n != "1" {
		t.Error("a Capacity ended by evidence that is too old")
	}
	at = time.Time{}
	w.wantPhase("released resources_gone")
}

// Three minutes without an observation: a2p does not know any more, and says what it knew.
func TestStaleObservation(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.wantPhase("ready observed")
	before := w.get("alice", teamA).capacity()
	w.gitlab.set(func(*http.Request) int { return 502 }, nil)
	age := func(age string) { w.exec("UPDATE capacity SET observed_at = now() - $1::interval", age) }
	age("170 seconds")
	w.wantPhase("ready observed")
	age("190 seconds")
	w.wantPhase("unknown observation_stale")
	a := w.get("alice", teamA).capacity()
	at := a["observed_at"].(string)
	for i, c := range a["conditions"].([]any) {
		c, was := c.(map[string]any), before["conditions"].([]any)[i].(map[string]any)
		if message := c["message"].(string); c["status"] != "Unknown" || c["reason"] != "observation_stale" || c["source"] != was["source"] ||
			!strings.Contains(message, at) || !strings.Contains(message, "It was True") || !strings.Contains(message, was["message"].(string)) {
			t.Errorf("condition: %v", c)
		}
	}
	for _, key := range []string{"parameters", "resources", "change"} {
		if !reflect.DeepEqual(a[key], before[key]) {
			t.Errorf("%s: %v, before %v", key, a[key], before[key])
		}
	}
	if n := w.query("SELECT count(*)::text FROM event WHERE data->>'reason' = 'observation_stale'"); n != "0" {
		t.Error("the age of an observation is recorded as a transition")
	}
	w.gitlab.set(nil, nil)
	w.wantPhase("ready observed")
	// One that ended does not get old.
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.kube.remove()
	w.follow()
	w.wantPhase("released resources_gone")
	age("1 year")
	w.wantPhase("released resources_gone")
}

// What an import brought, or an older release left, was never observed.
func TestNotObservedYet(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("on-main", small), 2), 202, "")
	w.gitlab.merge(2)
	w.want(w.send("bob", http.MethodPost, capacities, with("open", small), 3), 202, "")
	w.follow()
	forget(w)
	w.taken()
	w.kube.fail(500)
	a := w.get("alice", teamA)
	if a.phase() != "unknown not_observed" || len(a.capacity()["resources"].([]any)) != 0 || a.capacity()["parameters"].(map[string]any)["pods"] != 5.0 {
		t.Errorf("not observed: %s", a.raw)
	}
	sources := ""
	for _, c := range a.capacity()["conditions"].([]any) {
		c := c.(map[string]any)
		sources += fmt.Sprint(c["type"], c["status"], c["reason"], c["source"], " ")
	}
	if sources != "AcceptedUnknownnot_observedgitlab AppliedUnknownnot_observedgitlab AvailableUnknownnot_observedkubernetes " {
		t.Errorf("conditions: %s", sources)
	}
	if c := a.capacity()["change"].(map[string]any); c["state"] != "open" || c["plan"] != "none" || c["mergeability"] != "checking" {
		t.Errorf("change: %v", c)
	}
	list := func() (list string) {
		for _, c := range w.get("bob", capacities).body["capacities"].([]any) {
			c := c.(map[string]any)
			list += fmt.Sprint(c["name"], " ", c["on_main"], " ")
		}
		return list
	}
	if got := list(); got != "on-main true open false " {
		t.Errorf("bob lists %s", got)
	}
	w.kube.fail(0)
	w.wantPhase("requested awaiting_merge")
	if got := list(); got != "on-main true open false " {
		t.Errorf("after an observation bob lists %s", got)
	}
}

// Before a first look, main has what it had before a change that nobody merged.
func TestChangeNotObservedYet(t *testing.T) {
	for _, state := range []string{"opened", "closed", "merged", "release"} {
		w := newWorld(t)
		w.ready()
		w.follow()
		if state == "release" {
			w.want(w.release("alice", 2), 202, "")
			state = "opened"
		} else {
			w.want(w.change("alice", 2), 202, "")
		}
		want := 500.0
		if state == "merged" {
			w.gitlab.merge(2)
			want = 1000
		} else {
			w.state(2, state)
		}
		w.follow()
		forget(w)
		w.taken()
		shown := w.get("alice", teamA).capacity()["parameters"].(map[string]any)["cpu_millicores"]
		listed := w.get("alice", capacities).body["capacities"].([]any)[0].(map[string]any)["parameters"].(map[string]any)["cpu_millicores"]
		if shown != want || listed != want {
			t.Errorf("%s: %v millicores, %v in the list", state, shown, listed)
		}
	}
}

// between does something after the first query that reads what was seen.
type between struct{ then func() }

func (b *between) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, b, strings.Contains(d.SQL, "c.observation AS seen"))
}

func (b *between) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if first, _ := ctx.Value(b).(bool); first && b.then != nil {
		then := b.then
		b.then = nil
		then()
	}
}

// The merge is recorded between the two queries of a read.
func TestMergeDuringARead(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.wantPhase("ready observed")
	reader, b := w.start(), &between{}
	c := reader.database.Config()
	c.BeforeConnect = nil // it would put the configuration of the file back
	c.ConnConfig.Tracer = b
	pool, err := pgxpool.NewWithConfig(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reader.database = pool
	w.gitlab.merge(2)
	b.then = w.follow
	a := send(reader, requestOf("alice", http.MethodGet, teamA, "", ""))
	if state := a.capacity()["change"].(map[string]any)["state"]; a.phase() != "ready observed" || state != "open" {
		t.Errorf("%s beside a change that is %v", a.phase(), state)
	}
	w.want(w.release("alice", 3), 202, "")
	w.gitlab.merge(3)
	b.then = func() {
		w.kube.remove()
		w.follow()
		w.observe()
	}
	if a := send(reader, requestOf("alice", http.MethodGet, capacities, "", "")); len(a.body["capacities"].([]any)) != 1 {
		t.Errorf("the list was %s before the end", a.raw)
	}
	if b.then != nil || w.listed("alice") != "" {
		t.Error("nothing happened during the read")
	}
}
