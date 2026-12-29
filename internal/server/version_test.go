package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
	"github.com/chussenot/a2p/internal/ucp"
)

// former are the versions before 2027-01-01, which name the engine. Most tests ask as an agent of them, which
// shows that no answer of theirs has changed.
var former = []string{ucp.Version20261224, ucp.Version20261225}

const (
	laterX      = capacities + "/later.x"
	createLater = `{"kind":"later","name":"x","parameters":{"plan":"tiny","size":1}}`
	changeLater = `{"parameters":{"plan":"tiny","size":2}}`
	bothKinds   = `{"kinds":{"namespace":{},"later":{}}}`
)

// addLater puts a kind of the tests' own in the table until the test ends: one that came with this version,
// and has more than a redis to check. It can be attached, and has a plan with listed values, which
// cannot be changed, and a size. Its module executes it like a namespace, in a directory of its own. From
// 2027-01-01 on its connection has a form that no former version has.
// A server that starts afterwards has both. Not for a test that runs beside others.
func addLater(t *testing.T, since string) *capacity.Kind {
	t.Helper()
	k := *capacity.Lookup("namespace")
	k.Name, k.Prefix, k.Since, k.Attachable = "later", "later", since, true
	if since >= ucp.Version20270101 {
		k.Interface, k.Attributes, k.SecretKeys = "s3", []string{"bucket", "region", "parts"}, []string{"token"}
	}
	k.Parameters = []capacity.Parameter{
		{Name: "plan", Type: "string", Required: true, Minimum: 4, Maximum: 5, Values: []string{"tiny", "large"}, Immutable: true, Description: "Its plan."},
		{Name: "size", Type: "integer", Required: true, Minimum: 1, Maximum: 9, Description: "Its size."},
	}
	k.Plans = []capacity.Plan{{Name: "tiny", MemoryMiB: 1, StorageMiB: 2}, {Name: "large", MemoryMiB: 3, StorageMiB: 4}}
	remove := capacity.Add(&k)
	added = append(added, func(project *gitlab.Project, cluster *kube.Client) runplane.Module {
		return laterModule{terraform.New(project, cluster), cluster}
	})
	t.Cleanup(func() {
		remove()
		added = nil
	})
	return &k
}

type laterModule struct {
	runplane.Module
	cluster runplane.Objects
}

func (m laterModule) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Name, d.Kinds, d.Format, d.Providers = "later", []string{"later"}, 1, nil
	return d
}

func (laterModule) File(o runplane.Order) string { return "platform/later/" + o.Name + ".json" }

func (laterModule) Connection(o runplane.Order) *runplane.Connection {
	if o.Kind.Interface == "" {
		return nil
	}
	return &runplane.Connection{Interface: "s3", Attributes: map[string]any{"bucket": o.ResourceName(), "region": "eu-west-1", "parts": 3}}
}

// Observe finds one object, at /later/<name>.
func (m laterModule) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	e, err := m.Module.Observe(ctx, l)
	e.Resources = []capacity.Resource{runplane.NewSight(l, m.cluster).Resource(ctx, "Later", l.ResourceName(), "/later/"+l.Name, &struct{}{}, func() bool { return true })}
	return e, err
}

// A kind needs no line in the server: this one has what it needs in the table of kinds and in its module.
func TestKindWithoutALineInTheServer(t *testing.T) {
	addLater(t, ucp.Version20261225)
	declare(t, "2026-12-24", "2026-12-25")
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"later":{}}}`)
	if kinds, _ := w.finds("alice"); !slices.Equal(kinds, []string{"later"}) {
		t.Fatalf("the kinds are %v", kinds)
	}
	w.want(w.send("alice", http.MethodPost, capacities, createLater, 1), 202, "")
	w.wantSeen("requested awaiting_merge", "submitted")
	w.gitlab.merge(1)
	w.follow()
	w.kube.edit(func() { w.kube.objects["/later/x"] = "{}" })
	w.wantSeen("ready observed", "succeeded")
	w.want(w.send("alice", http.MethodPut, laterX, changeLater, 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.wantSeen("ready observed", "succeeded, succeeded")
	if a := w.get("alice", laterX); a.phase() != "ready observed" || !strings.Contains(a.raw, `"size":2`) {
		t.Errorf("after the change: %s", a.raw)
	}
	w.want(w.send("alice", http.MethodPost, laterX+"/release", "", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.wantSeen("releasing awaiting_provider", "succeeded, succeeded, merged")
	w.kube.edit(func() { delete(w.kube.objects, "/later/x") })
	w.wantSeen("released resources_gone ended", "succeeded, succeeded, succeeded")
	if _, ids := w.finds("alice"); len(ids) != 0 {
		t.Errorf("after the release: %v", ids)
	}
}

// versionOf is the version of the capability that the envelope of an answer names.
func versionOf(a reply) any {
	envelope, _ := a.body["ucp"].(map[string]any)
	capabilities, _ := envelope["capabilities"].(map[string]any)
	entries, _ := capabilities[ucp.CapabilityName].([]any)
	if len(entries) != 1 {
		return nil
	}
	return entries[0].(map[string]any)["version"]
}

// finds is what an agent sees: the kinds it may request and the ids of its Capacities.
func (w *world) finds(agent string) (kinds, ids []string) {
	w.t.Helper()
	a := w.get(agent, "/v1/kinds")
	w.want(a, 200, "")
	for _, k := range a.body["kinds"].([]any) {
		kinds = append(kinds, k.(map[string]any)["kind"].(string))
	}
	a = w.get(agent, capacities)
	w.want(a, 200, "")
	for _, c := range a.body["capacities"].([]any) {
		ids = append(ids, c.(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	return kinds, ids
}

func TestEveryKindHasAVersion(t *testing.T) {
	for _, k := range capacity.Kinds() {
		if !slices.Contains(ucp.Versions, k.Since) {
			t.Errorf("%s came with %q, which is no version of the capability", k.Name, k.Since)
		}
	}
}

// The envelope names the version that was negotiated with the profile as this server last read
// it, and a replay gets its receipt in the envelope of the version negotiated now.
func TestNegotiatedVersion(t *testing.T) {
	w := newWorld(t)
	first := w.create("alice", 1)
	w.want(first, 202, "")
	missing := capacities + "/namespace.none"
	if a, b := versionOf(first), versionOf(w.get("alice", missing)); a != "2026-12-24" || b != "2026-12-24" {
		t.Fatalf("a profile that declares 2026-12-24 only is answered in %v, and refused in %v", a, b)
	}

	// The profile gains the later version. A server that reads it now negotiates it; one that
	// has it cached does not, for an hour at most.
	declare(t, "2026-12-24", "2026-12-25")
	cached := w.server
	w.server = w.start()
	replayed := w.create("alice", 1)
	w.want(replayed, 202, "")
	if versionOf(replayed) != "2026-12-25" || !reflect.DeepEqual(replayed.body["receipt"], first.body["receipt"]) {
		t.Errorf("replayed under the later version: %s\nfirst: %s", replayed.raw, first.raw)
	}
	w.once()
	refused := w.get("alice", missing)
	w.want(refused, 200, "not_found")
	if versionOf(refused) != "2026-12-25" {
		t.Errorf("an outcome under both versions: %s", refused.raw)
	}
	if a := send(cached, requestOf("alice", http.MethodGet, teamA, "", "")); versionOf(a) != "2026-12-24" {
		t.Errorf("the server that cached the former profile: %s", a.raw)
	}

	declare(t, "2026-12-25")
	w.server = w.start()
	if a := w.get("alice", teamA); a.status != 200 || versionOf(a) != "2026-12-25" {
		t.Errorf("a profile that declares the later version only: %s", a.raw)
	}

	declare(t, "2027-06-01")
	w.server = w.start()
	a := w.get("alice", teamA)
	w.want(a, 200, "capabilities_incompatible")
	content := a.message()["content"].(string)
	if versionOf(a) != nil || !strings.Contains(content, "2026-12-24") || !strings.Contains(content, "2026-12-25") {
		t.Errorf("a version the server does not have: %s", a.raw)
	}
}

// To an agent whose profile has a former version, a kind that came later does not exist: it is
// in no list, and an operation that names it is answered like one that names an unknown kind,
// a replay included. Nothing is lost: the agent sees it again with a profile of the later version.
func TestLaterKindHidden(t *testing.T) {
	addLater(t, ucp.Version20261225)
	declare(t, "2026-12-24", "2026-12-25")
	w := newWorld(t)
	w.policy("alice", bothKinds)
	accepted := w.send("alice", http.MethodPost, capacities, createLater, 1)
	w.want(accepted, 202, "")
	w.want(w.create("alice", 2), 202, "")
	w.hiddenFromAFormerVersion("later", createLater, changeLater, accepted)
}

// hiddenFromAFormerVersion is for alice, whose profile declares both versions, and who has
// namespace.team-a and x of a kind of 2026-12-25, by the request with the key 1 that was
// accepted so. The keys from 3 on are free. beside are the ids of her other Capacities of kinds
// of 2026-12-25, which are hidden with x.
func (w *world) hiddenFromAFormerVersion(kind, create, change string, accepted reply, beside ...string) {
	t := w.t
	t.Helper()
	x := capacities + "/" + kind + ".x"
	all := func() {
		t.Helper()
		kinds, ids := w.finds("alice")
		want := append([]string{kind + ".x", "namespace.team-a"}, beside...)
		slices.Sort(want)
		if !reflect.DeepEqual(kinds, []string{"namespace", kind}) || !reflect.DeepEqual(ids, want) {
			t.Fatalf("with the later version, alice sees the kinds %v and the Capacities %v", kinds, ids)
		}
	}
	all()
	w.want(w.get("alice", x), 200, "")
	writes := w.writes()

	declare(t, "2026-12-24")
	w.server = w.start()
	if kinds, ids := w.finds("alice"); !reflect.DeepEqual(kinds, []string{"namespace"}) || !reflect.DeepEqual(ids, []string{"namespace.team-a"}) {
		t.Errorf("with the former version, alice sees the kinds %v and the Capacities %v", kinds, ids)
	}
	for _, tt := range []struct {
		name, method, path, body string
		key, status              int
		code                     string
	}{
		{"request", http.MethodPost, capacities, create, 3, 403, "forbidden"},
		{"replay of the accepted request", http.MethodPost, capacities, create, 1, 403, "forbidden"},
		{"inspect", http.MethodGet, x, "", 0, 200, "not_found"},
		{"history", http.MethodGet, x + "/history", "", 0, 200, "not_found"},
		{"change", http.MethodPut, x, change, 4, 403, "forbidden"},
		{"release", http.MethodPost, x + "/release", "", 5, 403, "forbidden"},
	} {
		ask := func(asked string) reply {
			k := ""
			if tt.key != 0 {
				k = key(tt.key)
			}
			return send(w.server, requestOf("alice", tt.method, strings.Replace(tt.path, kind, asked, 1), strings.Replace(tt.body, kind, asked, 1), k))
		}
		hidden, unknown := ask(kind), ask("nosuchkind")
		w.want(hidden, tt.status, tt.code)
		if hidden.raw != unknown.raw || strings.Contains(hidden.raw, kind) {
			t.Errorf("%s: a kind of a later version is answered\n%sand a kind that does not exist\n%s", tt.name, hidden.raw, unknown.raw)
		}
		if tt.code == "not_found" && versionOf(hidden) != "2026-12-24" {
			t.Errorf("%s: %s", tt.name, hidden.raw)
		}
	}
	w.wantWrites(writes)

	declare(t, "2026-12-24", "2026-12-25")
	w.server = w.start()
	all()
	replayed := w.send("alice", http.MethodPost, capacities, create, 1)
	w.want(replayed, 202, "")
	if !reflect.DeepEqual(replayed.body["receipt"], accepted.body["receipt"]) {
		t.Errorf("replayed once the kind is seen again: %s", replayed.raw)
	}
	w.wantWrites(writes)
}

// A policy that changes during a request has the agent admitted again. When its profile, read
// again by then, declares a former version only, the kind of the request does not exist for it
// any more: the answer is that of an unknown kind, and nothing is written.
func TestFormerVersionDuringARequest(t *testing.T) {
	w := newRedisWorld(t)
	changed := false
	w.gitlab.set(func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/raw") && !changed {
			changed = true
			w.policy("alice", `{"max_open_changes":9,"kinds":{"redis":{},"namespace":{}}}`)
			declare(t, "2026-12-24")
			w.server.profiles = ucp.NewResolver(true) // as when the time to keep a profile is over
		}
		return 0
	}, nil)
	hidden := w.send("alice", http.MethodPost, capacities, createRedis, 1)
	w.want(hidden, 403, "forbidden")
	if !changed {
		t.Fatal("the policy did not change during the request")
	}
	unknown := w.send("alice", http.MethodPost, capacities, strings.Replace(createRedis, "redis", "nosuchkind", 1), 1)
	if hidden.raw != unknown.raw {
		t.Errorf("a kind of a later version is answered\n%sand a kind that does not exist\n%s", hidden.raw, unknown.raw)
	}
	w.wantWrites(0)
	if got := w.query("SELECT count(*)::text FROM request"); got != "0" {
		t.Errorf("%s requests are recorded", got)
	}
	lines := w.logs.lines(t, "write")
	if len(lines) != 2 || lines[0]["outcome"] != "forbidden" || lines[0]["capacity"] != "redis.x" {
		t.Errorf("the log of the refusal: %v", lines)
	}
}

// refusedInUse is the answer to a refusal that only 2026-12-25 has a code for, made by the
// function that makes every refusal. TestInUseForAFormerVersion raises it with a release.
func refusedInUse(version string, logs *logBuffer, former string) reply {
	refusal := refuse("in_use", "These attachments name it: attachment.orders-team-a. Release them first.")
	refusal.former = former
	recorder := httptest.NewRecorder()
	(&Server{}).fail(recorder, &call{version: version, log: slog.New(slog.NewJSONHandler(logs, nil))}, refusal)
	a := reply{status: recorder.Code, header: recorder.Header(), raw: recorder.Body.String()}
	_ = json.Unmarshal(recorder.Body.Bytes(), &a.body)
	return a
}

// A refusal whose code the negotiated version does not have is 403 forbidden: its content says
// why and names no Capacity of a later kind, and the log has the code.
func TestRefusalTheVersionCannotName(t *testing.T) {
	w := &world{t: t}
	logs := &logBuffer{}
	former := refusedInUse("2026-12-24", logs, namedByAttachments)
	w.want(former, 403, "forbidden")
	if former.body["content"] != namedByAttachments || strings.Contains(former.raw, "attachment.") || former.body["ucp"] != nil {
		t.Errorf("for a former version: %s", former.raw)
	}
	lines := logs.lines(t, "refused without a code of the negotiated version")
	if len(lines) != 1 || lines[0]["code"] != "in_use" || lines[0]["version"] != "2026-12-24" {
		t.Errorf("the log: %v", lines)
	}

	later := refusedInUse("2026-12-25", logs, namedByAttachments)
	w.want(later, 200, "in_use")
	if later.message()["severity"] != "recoverable" || versionOf(later) != "2026-12-25" || !strings.Contains(later.raw, "attachment.orders-team-a") {
		t.Errorf("for the version that has the code: %s", later.raw)
	}
	if len(logs.lines(t, "refused without a code of the negotiated version")) != 1 {
		t.Error("a refusal that the version can name is logged as one it cannot")
	}

	if a := refusedInUse("2026-12-24", logs, ""); a.status != 403 || a.body["content"] == "" || strings.Contains(a.raw, "attachment.") {
		t.Errorf("without a text for former versions: %s", a.raw)
	}
}
