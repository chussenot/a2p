package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/ucp"
)

const (
	redisApplication = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-redis"
	redisPath        = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-redis-x"
	redisNamespace   = "/api/v1/namespaces/a2p-redis-x"
	redisFile        = "platform/a2p-redis/x.json"
	redisX           = "/v1/capacities/redis.x"
	createRedis      = `{"kind":"redis","name":"x","parameters":{"plan":"small"}}`
	mediumRedis      = `{"parameters":{"plan":"medium"}}`
	bothPlans        = `{"kinds":{"redis":{},"cache":{},"namespace":{}}}`
)

// newRedisWorld is a world whose agents declare every version of the capability. The policy of
// alice lists the plan small only; that of bob lists none, which allows both.
func newRedisWorld(t *testing.T) *world {
	t.Helper()
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"redis":{"values":{"plan":["small"]}},"cache":{},"namespace":{}}}`)
	w.policy("bob", bothPlans)
	return w
}

// redisInstalled is what Argo CD reports of the Application of redis.x: the file of main as
// the object, compared as it is, with this status. edit changes what Kubernetes answers.
func (w *world) redisInstalled(sync, health string, edit func(string) string) {
	w.t.Helper()
	var app map[string]any
	if err := json.Unmarshal([]byte(w.gitlab.files[redisFile]), &app); err != nil {
		w.t.Fatal(err)
	}
	app["status"] = map[string]any{
		"sync":   map[string]any{"status": sync, "comparedTo": map[string]any{"source": app["spec"].(map[string]any)["source"]}},
		"health": map[string]any{"status": health},
	}
	content, err := json.Marshal(app) // the keys in their order: spec before status
	if err != nil {
		w.t.Fatal(err)
	}
	object := string(content)
	if edit != nil {
		if object = edit(object); object == string(content) {
			w.t.Fatal("the edit changes nothing")
		}
	}
	w.kube.edit(func() { w.kube.objects[redisPath] = object })
}

// redisDelivered makes a2p-redis report the revision it compared and, unless status is empty,
// the Application of redis.x.
func (w *world) redisDelivered(compared int, status string) {
	w.delivers(redisApplication, "a2p-redis-x", compared, status)
}

func (w *world) redisNamespace(phase string) {
	w.kube.edit(func() { w.kube.objects[redisNamespace] = fmt.Sprintf(`{"status":{"phase":%q}}`, phase) })
}

// redis is what alice reads of redis.x after an observation, which must give this phase.
func (w *world) redis(phase string) reply {
	w.t.Helper()
	w.observe()
	a := w.get("alice", redisX)
	if a.phase() != phase {
		w.t.Fatalf("phase %q, want %q: %s", a.phase(), phase, a.raw)
	}
	return a
}

// readyRedis makes redis.x a ready Capacity of alice, by merge request 1, and returns its receipt.
func (w *world) readyRedis() reply {
	w.t.Helper()
	accepted := w.send("alice", http.MethodPost, capacities, createRedis, 1)
	w.want(accepted, 202, "")
	w.gitlab.merge(1) // commit 2
	w.redisDelivered(2, "Synced")
	w.redisInstalled("Synced", "Healthy", nil)
	w.redisNamespace("Active")
	w.redis("ready observed")
	return accepted
}

// kindOf is what an answer of GET /kinds says of one kind, or nil.
func kindOf(a reply, name string) map[string]any {
	kinds, _ := a.body["kinds"].([]any)
	for _, k := range kinds {
		if k := k.(map[string]any); k["kind"] == name {
			return k
		}
	}
	return nil
}

// What a redis says of itself to an agent that may request one: that it can be attached, the
// plans this agent may use with the settings of each, that a plan cannot be changed, and the
// five limits of capacity-redis. Then the two refusals of a plan.
func TestRedisKind(t *testing.T) {
	w := newRedisWorld(t)
	kinds := w.get("alice", "/v1/kinds")
	w.want(kinds, 200, "")
	kind := kindOf(kinds, "redis")
	if kind == nil || kind["attachable"] != true || kind["provisioner"] != "argocd" || len(kind["parameters"].([]any)) != 1 {
		t.Fatalf("redis for alice: %s", kinds.raw)
	}
	plan := kind["parameters"].([]any)[0].(map[string]any)
	if plan["name"] != "plan" || plan["type"] != "string" || plan["required"] != true || plan["immutable"] != true ||
		plan["minimum"] != 5.0 || plan["maximum"] != 6.0 || !reflect.DeepEqual(plan["values"], []any{"small"}) {
		t.Errorf("the plan for an agent whose policy lists small: %v", plan)
	}
	for _, said := range []string{
		"small has 64 MiB of memory and 512 MiB of storage", "medium has 256 MiB of memory and 2048 MiB of storage", "No plan has backups or a second pod",
	} {
		if !strings.Contains(plan["description"].(string), said) {
			t.Errorf("the description of the plan does not say that %s: %v", said, plan["description"])
		}
	}
	for _, limit := range []string{
		"very pod of the cluster can reach its port", "a2p does not encrypt the connection", "the password is the only protection",
		"one pod with one volume and no backup", "shows as reconciling until it starts or the redis is released",
	} {
		if !strings.Contains(kind["description"].(string), limit) {
			t.Errorf("the description of the kind does not say that %s: %v", limit, kind["description"])
		}
	}
	bob := kindOf(w.get("bob", "/v1/kinds"), "redis")
	if values := bob["parameters"].([]any)[0].(map[string]any)["values"]; !reflect.DeepEqual(values, []any{"small", "medium"}) {
		t.Errorf("the plans for an agent whose policy lists none: %v", values)
	}
	for _, other := range []string{"namespace", "cache"} {
		if k := kindOf(kinds, other); k == nil || k["attachable"] != nil {
			t.Errorf("%s for alice: %v", other, k)
		}
	}

	unknown := w.send("alice", http.MethodPost, capacities, strings.Replace(createRedis, "small", "large", 1), 1)
	w.want(unknown, 200, "invalid_parameters")
	if m := unknown.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "small, medium") {
		t.Errorf("a plan that redis does not have: %s", unknown.raw)
	}
	refused := w.send("alice", http.MethodPost, capacities, strings.Replace(createRedis, "small", "medium", 1), 1)
	w.want(refused, 200, "limit_exceeded")
	if m := refused.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "small") || strings.Contains(m["content"].(string), "medium") {
		t.Errorf("a plan that the policy does not allow: %s", refused.raw)
	}
	w.wantWrites(0)
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(createRedis, "small", "medium", 1), 1), 202, "")
	if file := w.gitlab.branches[w.gitlab.made[0]].content; !strings.Contains(file, `"memoryMiB": 256`) || !strings.Contains(file, `"storageMiB": 2048`) {
		t.Errorf("the file of a redis of the plan medium: %s", file)
	}
}

// The life of a redis: one file in a2p-redis, a connection that is a reference from the first
// inspection on, the evidence of a cache with a2p-redis as the parent that delivers, a plan
// that cannot be changed, and a release that says what is lost.
func TestRedisLifecycle(t *testing.T) {
	w := newRedisWorld(t)
	w.want(w.get("alice", redisX), 200, "not_found")
	accepted := w.send("alice", http.MethodPost, capacities, createRedis, 1)
	w.want(accepted, 202, "")
	if receipt := accepted.body["receipt"].(map[string]any); receipt["id"] != "redis.x" || !reflect.DeepEqual(receipt["parameters"], map[string]any{"plan": "small"}) {
		t.Errorf("the receipt: %s", accepted.raw)
	}
	requested := w.gitlab.branches[w.gitlab.made[0]]
	if requested.action != "create" || requested.path != redisFile || !strings.Contains(requested.content, `"memoryMiB": 64`) || !strings.Contains(requested.content, `"storageMiB": 512`) {
		t.Errorf("the merge request writes %s %s: %s", requested.action, requested.path, requested.content)
	}
	connection := map[string]any{"host": "redis.a2p-redis-x.svc", "port": 6379.0}
	connected := func(a reply) {
		t.Helper()
		if !reflect.DeepEqual(a.capacity()["connection"], connection) {
			t.Errorf("the connection of redis.x, %s: %s", a.capacity()["phase"], a.raw)
		}
	}
	connected(w.redis("requested awaiting_merge"))
	if list := w.get("alice", capacities); !strings.Contains(list.raw, `"id":"redis.x"`) || strings.Contains(list.raw+accepted.raw, "connection") {
		t.Errorf("the list or the receipt has a connection, or the list no redis: %s\n%s", list.raw, accepted.raw)
	}

	w.gitlab.merge(1) // commit 2
	content := w.gitlab.files[redisFile]
	if owner, p, err := capacity.Lookup("redis").Parse("x", []byte(content)); err != nil || owner != w.id("alice") || p["plan"] != "small" ||
		!strings.Contains(content, "resources-finalizer.argocd.argoproj.io") || !strings.Contains(content, `"name": "a2p-redis-x"`) {
		t.Errorf("%v: %s", err, content)
	}
	// What a2p-caches says of an Application of that name is nothing to a redis.
	w.delivers(cachesApplication, "a2p-redis-x", 2, "Synced")
	if status, message := applied(w.redis("unknown execution_unknown")); status != "Unknown" || !strings.Contains(message, "no Application a2p-redis.") {
		t.Errorf("without a2p-redis: %s, %s", status, message)
	}
	w.redisDelivered(1, "")
	w.redis("provisioning awaiting_execution")
	w.redisDelivered(2, "Synced")
	w.kube.edit(func() { w.kube.objects[redisPath] = content })
	w.redis("reconciling awaiting_provider")
	w.redisInstalled("Synced", "Progressing", nil)
	if a := w.redis("reconciling awaiting_provider"); !strings.Contains(a.raw, "Argo CD is installing the redis: Synced, Progressing.") {
		t.Errorf("a redis whose pod waits for its volume: %s", a.raw)
	}
	w.redisInstalled("Synced", "Healthy", nil)
	w.redisNamespace("Active")
	ready := w.redis("ready observed")
	connected(ready)
	if !strings.Contains(ready.raw, `{"kind":"Namespace","name":"a2p-redis-x","state":"matching"}`) || strings.Contains(ready.raw, "password") {
		t.Errorf("the namespace is not listed, or the answer names a password: %s", ready.raw)
	}

	// The policy first, then what cannot be changed, and nothing is written.
	writes := w.writes()
	w.want(w.send("alice", http.MethodPut, redisX, mediumRedis, 2), 200, "limit_exceeded")
	w.policy("alice", bothPlans)
	immutable := w.send("alice", http.MethodPut, redisX, mediumRedis, 2)
	w.want(immutable, 200, "invalid_parameters")
	if m := immutable.message(); len(immutable.body["messages"].([]any)) != 1 || m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "plan cannot be changed") {
		t.Errorf("a change of plan: %s", immutable.raw)
	}
	w.want(w.send("alice", http.MethodPut, redisX, `{"parameters":{"plan":"small"}}`, 2), 200, "no_change")
	w.wantWrites(writes)

	// Other kinds have no connection.
	w.want(w.create("alice", 2), 202, "")
	w.want(w.send("alice", http.MethodPost, capacities, createCache, 3), 202, "")
	for _, other := range []string{teamA, cacheX} {
		if a := w.get("alice", other); a.status != 200 || a.capacity() == nil || strings.Contains(a.raw, "connection") {
			t.Errorf("%s has a connection: %s", other, a.raw)
		}
	}

	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 4), 202, "")
	release := w.gitlab.requests[3]
	if removed := w.gitlab.branches[release.branch]; removed.action != "delete" || removed.path != redisFile {
		t.Errorf("the release writes %s %s", removed.action, removed.path)
	}
	if !strings.Contains(release.description, "Merging destroys the redis, its keys, its volume and its users: nothing of them can be restored") {
		t.Errorf("the owner is not told what is lost: %s", release.description)
	}
	w.gitlab.merge(4) // commit 3
	connected(w.redis("releasing awaiting_execution"))
	w.redisDelivered(3, "")
	w.kube.edit(func() { delete(w.kube.objects, redisPath) })
	w.redisNamespace("Terminating")
	w.redis("releasing awaiting_provider")
	w.want(w.send("bob", http.MethodPost, capacities, createRedis, 5), 200, "name_unavailable")
	w.kube.edit(func() { delete(w.kube.objects, redisNamespace) })
	w.redis("released resources_gone")
	w.want(w.send("bob", http.MethodPost, capacities, createRedis, 5), 202, "")
}

// The observation of a redis is that of a cache. A redis that is on main and executed: what
// Argo CD says of its Application decides, and a pod that does not start stays reconciling.
func TestRedisEvidence(t *testing.T) {
	first := func(old, with string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, with, 1) }
	}
	last := func(old, with string) func(string) string {
		return func(s string) string {
			i := strings.LastIndex(s, old)
			return s[:i] + with + s[i+len(old):]
		}
	}
	for _, tt := range []struct {
		name         string
		sync, health string // empty: Argo CD has no such Application
		edit         func(string) string
		phase        string
		says         string
	}{
		{"absent", "", "", nil, "drifted differs_from_main", ""},
		{"works", "Synced", "Healthy", nil, "ready observed", ""},
		{"its pod waits for its volume", "Synced", "Progressing", nil, "reconciling awaiting_provider", "Argo CD is installing the redis: Synced, Progressing."},
		{"its pod does not start, or stopped", "Synced", "Progressing", nil, "reconciling awaiting_provider", "Argo CD is installing the redis"},
		{"nothing installed yet", "OutOfSync", "Missing", nil, "reconciling awaiting_provider", "OutOfSync, Missing"},
		{"compared before its last change", "Synced", "Healthy", last(`"storageMiB":512`, `"storageMiB":2048`), "reconciling awaiting_provider", "has not looked at the redis"},
		{"the memory of another plan, by hand", "Synced", "Healthy", first(`"memoryMiB":64`, `"memoryMiB":256`), "drifted differs_from_main", ""},
		{"another plan with the same settings", "Synced", "Healthy", first(`"plan":"small"`, `"plan":"medium"`), "drifted differs_from_main", ""},
		{"a value added by hand", "Synced", "Healthy", first(`"plan":"small"`, `"image":"other","plan":"small"`), "drifted differs_from_main", ""},
		{"another owner", "Synced", "Healthy", first(`io/owner":"`, `io/owner":"another`), "drifted differs_from_main", ""},
		{"being deleted", "Synced", "Healthy", first(`"metadata":{`, `"metadata":{"deletionTimestamp":"2026-12-25T00:00:00Z",`), "drifted differs_from_main", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newRedisWorld(t)
			w.want(w.send("alice", http.MethodPost, capacities, createRedis, 1), 202, "")
			w.gitlab.merge(1)
			w.redisDelivered(2, "Synced")
			if tt.sync != "" {
				w.redisInstalled(tt.sync, tt.health, tt.edit)
			}
			if a := w.redis(tt.phase); !strings.Contains(a.raw, tt.says) {
				t.Errorf("%q is not in %s", tt.says, a.raw)
			}
		})
	}
}

// To an agent whose profile declares 2026-12-24 only, a redis does not exist, while it has
// one that is ready: lists, operations and a replay hide it, and it is there again afterwards.
func TestRedisHidden(t *testing.T) {
	w := newRedisWorld(t)
	w.policy("alice", `{"kinds":{"namespace":{},"redis":{}}}`)
	accepted := w.readyRedis()
	w.want(w.create("alice", 2), 202, "")
	w.hiddenFromAFormerVersion("redis", createRedis, mediumRedis, accepted)
	if a := w.redis("ready observed"); a.capacity()["connection"] == nil {
		t.Errorf("seen again: %s", a.raw)
	}
}

// The connection came with 2026-12-25: were redis of the first version, an answer of that
// version would not have the member.
func TestConnectionCameWithTheLaterVersion(t *testing.T) {
	w := newRedisWorld(t)
	w.readyRedis()
	redis := capacity.Lookup("redis")
	redis.Since = ucp.Version20261224
	t.Cleanup(func() { redis.Since = ucp.Version20261225 })
	declare(t, ucp.Version20261224)
	w.server = w.start()
	if a := w.get("alice", redisX); a.phase() != "ready observed" || versionOf(a) != ucp.Version20261224 || strings.Contains(a.raw, "connection") {
		t.Errorf("an answer of 2026-12-24: %s", a.raw)
	}
}

// The execution of a kind that Argo CD applies is judged in the Application that applies the
// directory of the kind, which has the name of that directory: platform/apps/ makes it so.
func TestParentApplications(t *testing.T) {
	for _, k := range capacity.Kinds() {
		if k.Executes != "argocd" {
			continue
		}
		parent := path.Base(k.Directory())
		content, err := os.ReadFile("../../platform/apps/" + parent + ".yaml")
		if err != nil {
			t.Errorf("%s: %v", k.Name, err)
			continue
		}
		for _, line := range []string{"\n  name: " + parent + "\n", "\n    path: " + k.Directory() + "\n"} {
			if !strings.Contains(string(content), line) {
				t.Errorf("%s: platform/apps/%s.yaml has no line %q", k.Name, parent, strings.TrimSpace(line))
			}
		}
	}
}
