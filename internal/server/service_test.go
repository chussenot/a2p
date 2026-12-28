package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
	"github.com/chussenot/a2p/internal/ucp"
)

// services are the kinds that follow redis (ADR-0014), each with what its own specification
// states: a later service is a row here. What is common to them is tested once, below.
var services = []serviceCase{{
	kind:   "postgresql",
	small:  []string{`"memoryMiB":256`, `"storageMiB":1024`, `"maxConnections":30`},
	medium: []string{`"memoryMiB":1024`, `"storageMiB":4096`, `"maxConnections":100`},
	sizes: []string{
		"small has 256 MiB of memory, 1024 MiB of storage and 30 connections", "medium has 1024 MiB of memory, 4096 MiB of storage and 100 connections",
		"No plan has backups or a second pod",
	},
	limits: []string{
		"very pod of the cluster can reach its port", "a2p does not encrypt the connection", "the password is the only protection",
		"one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the postgresql is released",
	},
	host: "postgresql.a2p-pg-x.svc", port: 5432,
	keys: []any{"host", "port", "username", "password", "database", "url", "rotation"},
	loss: "Merging destroys the postgresql, its database, its volume and its roles: nothing of them can be restored",
}, {
	kind:   "mysql",
	small:  []string{`"memoryMiB":512`, `"storageMiB":2048`, `"maxConnections":30`},
	medium: []string{`"memoryMiB":1536`, `"storageMiB":8192`, `"maxConnections":100`},
	sizes: []string{
		"small has 512 MiB of memory, 2048 MiB of storage and 30 connections", "medium has 1536 MiB of memory, 8192 MiB of storage and 100 connections",
		"No plan has backups or a second pod",
	},
	limits: []string{
		"very pod of the cluster can reach its port", "a2p does not encrypt the connection", "the password is the only protection",
		"one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the mysql is released", "The name of an attachment to it has 28 characters at most",
		"fails after the release of that attachment until it is made again", "must ask for the server's public key",
	},
	host: "mysql.a2p-mysql-x.svc", port: 3306,
	keys: []any{"host", "port", "username", "password", "database", "url", "rotation"},
	loss: "Merging destroys the mysql, its database, its volume and its accounts: nothing of them can be restored",
}, {
	kind:   "rabbitmq",
	small:  []string{`"memoryMiB":384`, `"storageMiB":1024`},
	medium: []string{`"memoryMiB":1024`, `"storageMiB":4096`},
	sizes: []string{
		"small has 384 MiB of memory and 1024 MiB of storage", "medium has 1024 MiB of memory and 4096 MiB of storage",
		"No plan has backups or a second pod",
	},
	limits: []string{
		"very pod of the cluster can reach its port", "a2p does not encrypt the connection", "the password is the only protection",
		"one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the rabbitmq is released",
		"It stops accepting messages when it uses 40 percent of the memory of its plan",
	},
	host: "rabbitmq.a2p-rmq-x.svc", port: 5672,
	keys: []any{"host", "port", "username", "password", "vhost", "url", "rotation"},
	loss: "Merging destroys the rabbitmq, its queues, its messages, its volume and its users: nothing of them can be restored",
}, {
	kind:   "kafka",
	small:  []string{`"memoryMiB":768`, `"storageMiB":2048`},
	medium: []string{`"memoryMiB":2048`, `"storageMiB":8192`},
	sizes: []string{
		"small has 768 MiB of memory and 2048 MiB of storage", "medium has 2048 MiB of memory and 8192 MiB of storage",
		"No plan has backups or a second pod",
	},
	limits: []string{
		"very pod of the cluster can reach its port", "a2p does not encrypt the connection", "the password is the only protection",
		"one pod with one volume and no backup", "a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the kafka is released",
		"Messages are kept seven days, whatever their size", "segments of 64 MiB",
	},
	host: "kafka.a2p-kafka-x.svc", port: 9092,
	keys: []any{"host", "port", "bootstrap", "username", "password", "mechanism", "protocol", "rotation"},
	loss: "Merging destroys the kafka, its topics, its messages, its volume and its users: nothing of them can be restored",
}}

// serviceCase is what the specification of a service states of it.
type serviceCase struct {
	kind          string
	small, medium []string // the settings of each plan, as the source of the Application has them
	sizes         []string // what the description of the plan says
	limits        []string // what the description of the kind says
	host          string   // of the service x
	port          float64
	keys          []any  // of the Secret of an attachment to it
	loss          string // what the merge request of a release says
}

// service is x of a kind that is observed like a cache, in a world: its file, its objects in
// the cluster, and what alice reads of it.
type service struct {
	*world
	kind runplanetest.Kind
}

func (w *world) service(kind string) service { return service{w, withModule(kind)} }

func (s service) file() string   { return s.kind.Path("x") }
func (s service) url() string    { return capacities + "/" + capacity.ID(s.kind.Name, "x") }
func (s service) object() string { return applicationPath(s.kind.ResourceName("x")) }

// creation is the body of the request for x with this plan, and changeTo that of a change to it.
func (s service) creation(plan string) string {
	return fmt.Sprintf(`{"kind":%q,"name":"x","parameters":{"plan":%q}}`, s.kind.Name, plan)
}

func (s service) changeTo(plan string) string { return fmt.Sprintf(`{"parameters":{"plan":%q}}`, plan) }

// allowed is a policy with the kind, the plans it lists when it lists any, and namespaces.
func (s service) allowed(plans ...string) string {
	values := ""
	if len(plans) > 0 {
		listed, _ := json.Marshal(plans)
		values = `"values":{"plan":` + string(listed) + `}`
	}
	return fmt.Sprintf(`{"kinds":{%q:{%s},"namespace":{}}}`, s.kind.Name, values)
}

// installed is what Argo CD reports of the Application of x: the file of main as the object,
// compared as it is, with this status. edit changes what Kubernetes answers.
func (s service) installed(sync, health string, edit func(string) string) {
	s.t.Helper()
	var app map[string]any
	if err := json.Unmarshal([]byte(s.gitlab.files[s.file()]), &app); err != nil {
		s.t.Fatal(err)
	}
	app["status"] = map[string]any{
		"sync":   map[string]any{"status": sync, "comparedTo": map[string]any{"source": app["spec"].(map[string]any)["source"]}},
		"health": map[string]any{"status": health},
	}
	content, err := json.Marshal(app) // the keys in their order: spec before status
	if err != nil {
		s.t.Fatal(err)
	}
	object := string(content)
	if edit != nil {
		if object = edit(object); object == string(content) {
			s.t.Fatal("the edit changes nothing")
		}
	}
	s.kube.edit(func() { s.kube.objects[s.object()] = object })
}

// delivered makes the parent of the kind report the revision it compared and, unless status
// is empty, the Application of x.
func (s service) delivered(compared int, status string) {
	s.delivers(applicationPath(path.Base(s.kind.Directory())), s.kind.ResourceName("x"), compared, status)
}

// namespace gives the namespace of x this phase, or removes it when the phase is empty.
func (s service) namespace(phase string) {
	at := "/api/v1/namespaces/" + s.kind.ResourceName("x")
	s.kube.edit(func() {
		if s.kube.objects[at] = fmt.Sprintf(`{"status":{"phase":%q}}`, phase); phase == "" {
			delete(s.kube.objects, at)
		}
	})
}

// read is what alice reads of x after an observation, which must give this phase.
func (s service) read(phase string) reply {
	s.t.Helper()
	s.observe()
	a := s.get("alice", s.url())
	if a.phase() != phase {
		s.t.Fatalf("phase %q, want %q: %s", a.phase(), phase, a.raw)
	}
	return a
}

// ready makes x a ready Capacity of alice, of the plan small, by merge request 1, and returns its receipt.
func (s service) ready() reply {
	s.t.Helper()
	accepted := s.send("alice", http.MethodPost, capacities, s.creation("small"), 1)
	s.want(accepted, 202, "")
	s.gitlab.merge(1) // commit 2
	s.delivered(2, "Synced")
	s.installed("Synced", "Healthy", nil)
	s.namespace("Active")
	s.read("ready observed")
	return accepted
}

// newServiceWorld is a world whose agents declare every version of the capability. The policy
// of alice lists the plan small only; that of bob lists none, which allows both.
func newServiceWorld(t *testing.T, kind string) service {
	t.Helper()
	declare(t, ucp.Versions...)
	s := newWorld(t).service(kind)
	s.policy("alice", s.allowed("small"))
	s.policy("bob", s.allowed())
	return s
}

// newAttachedWorld is a world where alice may request an attachment and has what the
// attachment x to a service of this kind names: orders, of that kind, and the namespace team-a.
func newAttachedWorld(t *testing.T, kind string) *world {
	t.Helper()
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", fmt.Sprintf(`{"kinds":{"attachment":{},%q:{},"namespace":{}}}`, kind))
	w.owns("alice", kind, "orders", capacity.Parameters{"plan": "small"})
	w.owns("alice", "namespace", "team-a", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	return w
}

// indented is a setting as the file of main has it.
func indented(setting string) string { return strings.Replace(setting, `":`, `": `, 1) }

// What a service says of itself to an agent that may request one: the plans this agent may
// use with the numbers of each, that a plan cannot be changed, and the limits its
// specification states. Then the two refusals of a plan.
func TestServiceKind(t *testing.T) {
	for _, tt := range services {
		t.Run(tt.kind, func(t *testing.T) {
			s := newServiceWorld(t, tt.kind)
			kinds := s.get("alice", "/v1/kinds")
			s.want(kinds, 200, "")
			kind := kindOf(kinds, tt.kind)
			if kind == nil || kind["provisioner"] != "argocd" || len(kind["parameters"].([]any)) != 1 || (kind["attachable"] == true) != s.kind.Attachable {
				t.Fatalf("%s for alice: %s", tt.kind, kinds.raw)
			}
			plan := kind["parameters"].([]any)[0].(map[string]any)
			if plan["name"] != "plan" || plan["type"] != "string" || plan["required"] != true || plan["immutable"] != true ||
				plan["minimum"] != 5.0 || plan["maximum"] != 6.0 || !reflect.DeepEqual(plan["values"], []any{"small"}) {
				t.Errorf("the plan for an agent whose policy lists small: %v", plan)
			}
			for _, said := range tt.sizes {
				if !strings.Contains(plan["description"].(string), said) {
					t.Errorf("the description of the plan does not say that %s: %v", said, plan["description"])
				}
			}
			for _, limit := range tt.limits {
				if !strings.Contains(kind["description"].(string), limit) {
					t.Errorf("the description of the kind does not say that %s: %v", limit, kind["description"])
				}
			}
			bob := kindOf(s.get("bob", "/v1/kinds"), tt.kind)
			if values := bob["parameters"].([]any)[0].(map[string]any)["values"]; !reflect.DeepEqual(values, []any{"small", "medium"}) {
				t.Errorf("the plans for an agent whose policy lists none: %v", values)
			}

			unknown := s.send("alice", http.MethodPost, capacities, s.creation("large"), 1)
			s.want(unknown, 200, "invalid_parameters")
			if m := unknown.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "small, medium") {
				t.Errorf("a plan that %s does not have: %s", tt.kind, unknown.raw)
			}
			refused := s.send("alice", http.MethodPost, capacities, s.creation("medium"), 1)
			s.want(refused, 200, "limit_exceeded")
			if m := refused.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "small") || strings.Contains(m["content"].(string), "medium") {
				t.Errorf("a plan that the policy does not allow: %s", refused.raw)
			}
			s.wantWrites(0)
			s.want(s.send("bob", http.MethodPost, capacities, s.creation("medium"), 1), 202, "")
			file := s.gitlab.branches[s.gitlab.made[0]].content
			for _, setting := range tt.medium {
				if !strings.Contains(file, indented(setting)) {
					t.Errorf("the file of the plan medium has no %s: %s", setting, file)
				}
			}
		})
	}
}

// The life of a service: one file in the directory of its kind, a connection that is a
// reference from the first inspection on, the evidence of a cache with the Application of
// that directory as the parent that delivers, a plan that cannot be changed, and a release
// that says what is lost and ends when the Application and the namespace are gone.
func TestServiceLifecycle(t *testing.T) {
	for _, tt := range services {
		t.Run(tt.kind, func(t *testing.T) {
			s := newServiceWorld(t, tt.kind)
			id, resource, parent := capacity.ID(tt.kind, "x"), s.kind.ResourceName("x"), path.Base(s.kind.Directory())
			s.want(s.get("alice", s.url()), 200, "not_found")
			accepted := s.send("alice", http.MethodPost, capacities, s.creation("small"), 1)
			s.want(accepted, 202, "")
			if receipt := accepted.body["receipt"].(map[string]any); receipt["id"] != id || !reflect.DeepEqual(receipt["parameters"], map[string]any{"plan": "small"}) {
				t.Errorf("the receipt: %s", accepted.raw)
			}
			// One file, in the directory that the parent applies: no other Application changes.
			requested := s.gitlab.branches[s.gitlab.made[0]]
			if requested.action != "create" || requested.path != "platform/"+parent+"/x.json" || len(s.gitlab.made) != 1 || s.writes() != 2 {
				t.Errorf("the merge request writes %s %s, in %d branches and %d writes", requested.action, requested.path, len(s.gitlab.made), s.writes())
			}
			for _, setting := range tt.small {
				if !strings.Contains(requested.content, indented(setting)) {
					t.Errorf("the file of the plan small has no %s: %s", setting, requested.content)
				}
			}
			connection := map[string]any{"host": tt.host, "port": tt.port}
			connected := func(a reply) {
				t.Helper()
				if !reflect.DeepEqual(a.capacity()["connection"], connection) {
					t.Errorf("the connection of %s, %s: %s", id, a.capacity()["phase"], a.raw)
				}
			}
			connected(s.read("requested awaiting_merge"))
			if list := s.get("alice", capacities); !strings.Contains(list.raw, `"id":"`+id+`"`) || strings.Contains(list.raw+accepted.raw, "connection") {
				t.Errorf("the list or the receipt has a connection, or the list no %s: %s\n%s", tt.kind, list.raw, accepted.raw)
			}

			s.gitlab.merge(1) // commit 2
			content := s.gitlab.files[s.file()]
			if owner, p, err := s.kind.Parse("x", []byte(content)); err != nil || owner != s.id("alice") || p["plan"] != "small" ||
				!strings.Contains(content, "resources-finalizer.argocd.argoproj.io") || !strings.Contains(content, `"name": "`+resource+`"`) ||
				!strings.Contains(content, `"a2p.chussenot.github.io/owner": "`+s.id("alice")+`"`) || !strings.Contains(content, `"path": "platform/`+tt.kind+`"`) {
				t.Errorf("%v: %s", err, content)
			}
			// What the parent of another kind says of an Application of that name is nothing to it.
			s.delivers(redisApplication, resource, 2, "Synced")
			if status, message := applied(s.read("unknown execution_unknown")); status != "Unknown" || !strings.Contains(message, "no Application "+parent+".") {
				t.Errorf("without %s: %s, %s", parent, status, message)
			}
			s.delivered(1, "")
			s.read("provisioning awaiting_execution")
			s.delivered(2, "Synced")
			s.kube.edit(func() { s.kube.objects[s.object()] = content })
			s.read("reconciling awaiting_provider")
			// A pod that waits for its volume, does not start, or does not answer on its port yet.
			s.installed("Synced", "Progressing", nil)
			if a := s.read("reconciling awaiting_provider"); !strings.Contains(a.raw, "Argo CD is installing the "+tt.kind+": Synced, Progressing.") {
				t.Errorf("a %s whose pod is not ready: %s", tt.kind, a.raw)
			}
			s.installed("Synced", "Healthy", nil)
			s.namespace("Active")
			ready := s.read("ready observed")
			connected(ready)
			if !strings.Contains(ready.raw, `{"kind":"Namespace","name":"`+resource+`","state":"matching"}`) || strings.Contains(ready.raw, "password") {
				t.Errorf("the namespace is not listed, or the answer names a password: %s", ready.raw)
			}

			// The policy first, then what cannot be changed, and nothing is written.
			writes := s.writes()
			s.want(s.send("alice", http.MethodPut, s.url(), s.changeTo("medium"), 2), 200, "limit_exceeded")
			s.policy("alice", s.allowed())
			immutable := s.send("alice", http.MethodPut, s.url(), s.changeTo("medium"), 2)
			s.want(immutable, 200, "invalid_parameters")
			if m := immutable.message(); len(immutable.body["messages"].([]any)) != 1 || m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "plan cannot be changed") {
				t.Errorf("a change of plan: %s", immutable.raw)
			}
			s.want(s.send("alice", http.MethodPut, s.url(), s.changeTo("small"), 2), 200, "no_change")
			s.wantWrites(writes)

			s.want(s.send("alice", http.MethodPost, s.url()+"/release", "", 2), 202, "")
			release := s.gitlab.requests[1]
			if removed := s.gitlab.branches[release.branch]; removed.action != "delete" || removed.path != s.file() {
				t.Errorf("the release writes %s %s", removed.action, removed.path)
			}
			if !strings.Contains(release.description, tt.loss) {
				t.Errorf("the owner is not told what is lost: %s", release.description)
			}
			s.gitlab.merge(2) // commit 3
			connected(s.read("releasing awaiting_execution"))
			s.delivered(3, "")
			// Neither the Application alone nor the namespace alone is the end.
			application := s.kube.objects[s.object()]
			s.kube.edit(func() { delete(s.kube.objects, s.object()) })
			s.namespace("Terminating")
			s.read("releasing awaiting_provider")
			s.want(s.send("bob", http.MethodPost, capacities, s.creation("small"), 3), 200, "name_unavailable")
			s.kube.edit(func() { s.kube.objects[s.object()] = application })
			s.namespace("")
			s.read("releasing awaiting_provider")
			s.kube.edit(func() { delete(s.kube.objects, s.object()) })
			s.read("released resources_gone")
			s.want(s.send("bob", http.MethodPost, capacities, s.creation("small"), 3), 202, "")
		})
	}
}

// The observation of a service is that of a cache. A service that is on main and executed:
// what Argo CD says of its Application decides, and a pod that does not start stays reconciling.
func TestServiceEvidence(t *testing.T) {
	first := func(old, with string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, with, 1) }
	}
	last := func(old, with string) func(string) string {
		return func(s string) string {
			i := strings.LastIndex(s, old)
			return s[:i] + with + s[i+len(old):]
		}
	}
	type evidence struct {
		name         string
		sync, health string // empty: Argo CD has no such Application
		edit         func(string) string
		phase        string
		says         string
	}
	for _, tt := range services {
		rows := []evidence{
			{"absent", "", "", nil, "drifted differs_from_main", ""},
			{"works", "Synced", "Healthy", nil, "ready observed", ""},
			{"its pod does not start, stopped, or does not answer yet", "Synced", "Progressing", nil, "reconciling awaiting_provider", "Argo CD is installing the " + tt.kind + ": Synced, Progressing."},
			{"nothing installed yet", "OutOfSync", "Missing", nil, "reconciling awaiting_provider", "OutOfSync, Missing"},
			{"another plan with the same settings", "Synced", "Healthy", first(`"plan":"small"`, `"plan":"medium"`), "drifted differs_from_main", ""},
			{"a value added by hand", "Synced", "Healthy", first(`"plan":"small"`, `"image":"other","plan":"small"`), "drifted differs_from_main", ""},
			{"another owner", "Synced", "Healthy", first(`io/owner":"`, `io/owner":"another`), "drifted differs_from_main", ""},
			{"being deleted", "Synced", "Healthy", first(`"metadata":{`, `"metadata":{"deletionTimestamp":"2026-12-25T00:00:00Z",`), "drifted differs_from_main", ""},
		}
		// Each number of the plan: Argo CD compared another one, or the Application has another one.
		for i, setting := range tt.small {
			rows = append(rows,
				evidence{"compared before its last change, " + setting, "Synced", "Healthy", last(setting, tt.medium[i]), "reconciling awaiting_provider", "has not looked at the " + tt.kind},
				evidence{"by hand, " + tt.medium[i], "Synced", "Healthy", first(setting, tt.medium[i]), "drifted differs_from_main", ""})
		}
		for _, row := range rows {
			t.Run(tt.kind+"/"+row.name, func(t *testing.T) {
				s := newServiceWorld(t, tt.kind)
				s.want(s.send("alice", http.MethodPost, capacities, s.creation("small"), 1), 202, "")
				s.gitlab.merge(1)
				s.delivered(2, "Synced")
				if row.sync != "" {
					s.installed(row.sync, row.health, row.edit)
				}
				if a := s.read(row.phase); !strings.Contains(a.raw, row.says) {
					t.Errorf("%q is not in %s", row.says, a.raw)
				}
			})
		}
	}
}

// Observing a service costs what observing a redis costs: the same calls to GitLab and to
// Kubernetes, for the same objects of its own, and no Secret.
func TestServiceIsObservedLikeARedis(t *testing.T) {
	cost := func(kind string) (gitlab, kube int, seen []string) {
		s := newServiceWorld(t, kind)
		s.ready()
		s.gitlab.mu.Lock()
		gitlab = s.gitlab.calls
		s.gitlab.mu.Unlock()
		s.kube.edit(func() { kube, s.kube.seen = s.kube.calls, nil })
		s.observe()
		s.gitlab.mu.Lock()
		gitlab = s.gitlab.calls - gitlab
		s.gitlab.mu.Unlock()
		s.kube.edit(func() {
			kube = s.kube.calls - kube
			for _, at := range s.kube.seen {
				seen = append(seen, strings.ReplaceAll(strings.ReplaceAll(at, s.kind.ResourceName("x"), "X"), path.Base(s.kind.Directory()), "PARENT"))
			}
		})
		return gitlab, kube, seen
	}
	gitlab, kube, seen := cost("redis")
	if kube == 0 || len(seen) != kube {
		t.Fatalf("the observation of a redis: %d calls to Kubernetes, %v", kube, seen)
	}
	for _, tt := range services {
		g, k, s := cost(tt.kind)
		if g != gitlab || k != kube || !reflect.DeepEqual(s, seen) {
			t.Errorf("%s: %d calls to GitLab and %d to Kubernetes, %v; a redis: %d and %d, %v", tt.kind, g, k, s, gitlab, kube, seen)
		}
		if strings.Contains(strings.Join(s, " "), "secrets") {
			t.Errorf("%s: a Secret was read: %v", tt.kind, s)
		}
	}
}

// To an agent whose profile declares 2026-12-24 only, a service does not exist, while it has
// one that is ready: lists, operations and a replay hide it, and it is there again afterwards.
func TestServiceHidden(t *testing.T) {
	for _, tt := range services {
		t.Run(tt.kind, func(t *testing.T) {
			s := newServiceWorld(t, tt.kind)
			s.policy("alice", fmt.Sprintf(`{"kinds":{"namespace":{},%q:{}}}`, tt.kind))
			accepted := s.ready()
			s.want(s.create("alice", 2), 202, "")
			s.hiddenFromAFormerVersion(tt.kind, s.creation("small"), s.changeTo("medium"), accepted)
			if a := s.read("ready observed"); a.capacity()["connection"] == nil {
				t.Errorf("seen again: %s", a.raw)
			}
		})
	}
}

// A service can be attached: the attachment is requested, written and observed as one to a
// redis, its file names the kind and the namespace of its service, its connection names the
// keys that the Secret has for that kind and no value, and the service is in use while it lives.
func TestServiceAttachment(t *testing.T) {
	for _, tt := range services {
		t.Run(tt.kind, func(t *testing.T) {
			w := newAttachedWorld(t, tt.kind)
			k := capacity.Lookup(tt.kind)
			if kind := kindOf(w.get("alice", "/v1/kinds"), tt.kind); kind == nil || kind["attachable"] != true {
				t.Fatalf("%s for alice: %v", tt.kind, kind)
			}
			accepted := w.send("alice", http.MethodPost, capacities, attach("x", tt.kind+".orders", "team-a", "cache"), 1)
			w.want(accepted, 202, "")
			file := w.gitlab.branches[w.gitlab.made[0]]
			toRedis, _ := withModule("attachment").Render("x", w.id("alice"), capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1})
			want := strings.NewReplacer(`"serviceKind": "redis"`, `"serviceKind": "`+tt.kind+`"`, `"serviceNamespace": "a2p-redis-orders"`, `"serviceNamespace": "`+k.ResourceName("orders")+`"`).Replace(string(toRedis))
			if file.path != attachmentFile || file.content != want || want == string(toRedis) {
				t.Errorf("the merge request writes %s: %s", file.path, file.content)
			}
			w.gitlab.merge(1) // commit 2
			w.attachmentsDelivered(2, "Synced")
			w.attached(attached{phase: "Succeeded"})
			ready := w.attachment("ready observed")
			secret := map[string]any{"namespace": "a2p-ns-team-a", "name": "a2p-att-cache", "keys": tt.keys}
			if !reflect.DeepEqual(ready.capacity()["connection"], map[string]any{"secret": secret}) {
				t.Errorf("the connection of an attachment to a %s: %s", tt.kind, ready.raw)
			}
			w.kube.edit(func() {
				for _, at := range w.kube.seen {
					if strings.Contains(at, "/secrets") {
						t.Errorf("the server asked Kubernetes for %s", at)
					}
				}
			})

			// The service is in use, and nothing is written.
			writes, before := w.writes(), w.requests()
			w.inUse(w.send("alice", http.MethodPost, capacities+"/"+tt.kind+".orders/release", "", 2), inUseByX)
			w.wantWrites(writes)
			if got := w.requests(); got != before {
				t.Errorf("%s requests are recorded, there were %s", got, before)
			}
		})
	}
}

// A mysql limits the name of its attachments to 28 characters (capacity-mysql, "Attachment to
// a mysql"): a longer one is refused with the parameters, and nothing is written.
func TestNameOfAnAttachmentToAMysql(t *testing.T) {
	w := newAttachedWorld(t, "mysql")
	long := strings.Repeat("a", 29)
	refused := w.send("alice", http.MethodPost, capacities, attach(long, "mysql.orders", "team-a", "db"), 1)
	w.want(refused, 200, "invalid_parameters")
	if m := refused.message(); m["path"] != "$.name" || !strings.Contains(m["content"].(string), "28") {
		t.Errorf("a name of 29 characters: %s", refused.raw)
	}
	w.wantWrites(0)
	w.want(w.send("alice", http.MethodPost, capacities, attach(long[1:], "mysql.orders", "team-a", "db"), 2), 202, "")
}
