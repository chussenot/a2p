package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store/storetest"
	"github.com/chussenot/a2p/internal/ucp"
)

// What an operator offers in these tests, beside what the code does.
const (
	// Two commits with the charts.
	v1 = "1111111111111111111111111111111111111111"
	v2 = "2222222222222222222222222222222222222222"

	localB = `{"name":"local-b","provider":"kubernetes","environment":"development","argocd":{"project":"a2p-local-b","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"` + v1 + `"}},` +
		`{"name":"local","provider":"kubernetes","environment":"development","argocd":{"project":"default","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"` + v1 + `"}}`
	tinyInB       = `{"kind":"redis","plan":"tiny","module":"argocd","placements":["local-b","local"],"description":"64 MiB","settings":{"memory_mib":64,"storage_mib":256}}`
	attachmentInB = `{"kind":"attachment","module":"argocd","placements":["local-b"]}`

	createTiny  = `{"kind":"redis","name":"x","parameters":{"plan":"tiny"}}`
	mayTinyInB  = `{"placements":["local","local-b"],"kinds":{"redis":{"values":{"plan":["small","tiny"]}},"attachment":{},"namespace":{}}}`
	mayTiny     = `{"kinds":{"redis":{"values":{"plan":["tiny"]}}}}`
	redisInB    = "capacity/argocd/local-b/redis/x.json"
	redisHere   = "capacity/argocd/local/redis/x.json"
	attachedInB = "capacity/argocd/local-b/attachment/x.json"
	parentOfB   = "a2p-placement-local-b"
)

// offers starts the server again with these placements and offerings.
func (w *world) offers(placements, offerings string) {
	w.t.Helper()
	before, _, again := strings.Cut(w.config, `,"placements"`)
	if !again {
		before = strings.TrimSuffix(before, "}")
	}
	w.config = before + `,"placements":[` + placements + `],"offerings":[` + offerings + `]}`
	w.server = w.start()
}

// newPlacementWorld is a world with these offers, where alice can have them in both placements.
func newPlacementWorld(t *testing.T) *world {
	t.Helper()
	declare(t, former...)
	w := newWorld(t)
	w.offers(localB, tinyInB+","+attachmentInB)
	w.policy("alice", mayTinyInB)
	return w
}

// placed is redis.x with a file of format 2 in this placement.
func (w *world) placed(placement string) service {
	s := w.service("redis")
	s.kind.Format, s.kind.Placement = 2, placement
	return s
}

// installedIn is what Argo CD reports of redis.x in a placement once it works.
func (w *world) installedIn(placement string, compared int) service {
	s := w.placed(placement)
	w.delivers(applicationPath("a2p-placement-"+placement), "a2p-redis-x", compared, "Synced")
	s.installed("Synced", "Healthy", nil)
	s.namespace("Active")
	return s
}

// Two agents, of which one may not have the plan: in 2027-01-01 each reads the plans that it can have.
func TestPlansOfTwoAgents(t *testing.T) {
	w := newPlacementWorld(t)
	w.policy("bob", `{"kinds":{"redis":{}}}`)
	declare(t, ucp.Versions...)
	w.server = w.start()
	plans := func(agent string) (names []any) {
		a := w.get(agent, "/v1/kinds")
		if strings.Contains(a.raw, "local") {
			t.Errorf("%s reads where: %s", agent, a.raw)
		}
		for _, p := range kindOf(a, "redis")["parameters"].([]any)[0].(map[string]any)["plans"].([]any) {
			names = append(names, p.(map[string]any)["plan"])
		}
		return names
	}
	if alice, bob := fmt.Sprint(plans("alice")), fmt.Sprint(plans("bob")); alice != "[small tiny]" || bob != "[small medium]" {
		t.Errorf("alice reads %s, and bob %s", alice, bob)
	}
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.follow()
	for _, path := range []string{capacities, capacities + "/redis.x", capacities + "/redis.x/history"} {
		if a := w.get("alice", path); a.status != http.StatusOK || strings.Contains(a.raw, "local") {
			t.Errorf("%s says where it is: %s", path, a.raw)
		}
	}
}

func TestPlacementIsChosen(t *testing.T) {
	const both = `{"placements":["local","local-b"],"kinds":{"redis":{"values":{"plan":["tiny"]}}}}`
	for name, tt := range map[string]struct{ policy, body, want string }{
		"the first of two":         {both, createTiny, redisInB},
		"the one that is open":     {mayTiny, createTiny, redisHere},
		"a plan of the code":       {mayTinyInB, createRedis, redisFile},
		"the plan is not named":    {`{"placements":["local-b"],"kinds":{"redis":{}}}`, createTiny, "limit_exceeded"},
		"no placement is open":     {`{"placements":["elsewhere"],"kinds":{"redis":{"values":{"plan":["tiny","small"]}}}}`, createTiny, "limit_exceeded"},
		"no such plan":             {both, strings.Replace(createTiny, "tiny", "large", 1), "invalid_parameters"},
		"the agent names one":      {both, strings.Replace(createTiny, `"plan"`, `"placement":"local-b","plan"`, 1), "invalid_parameters"},
		"the agent names a region": {both, strings.Replace(createTiny, `"plan"`, `"region":"eu-west-1","plan"`, 1), "invalid_parameters"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPlacementWorld(t)
			w.policy("alice", tt.policy)
			kinds := w.get("alice", "/v1/kinds").raw
			a := w.send("alice", http.MethodPost, capacities, tt.body, 1)
			for _, said := range []string{kinds, a.raw} {
				if strings.Contains(said, "local-b") && !strings.Contains(tt.body, "local-b") {
					t.Errorf("an agent reads where: %s", said)
				}
			}
			if !strings.HasSuffix(tt.want, ".json") {
				w.want(a, 200, tt.want)
				w.wantWrites(0)
				return
			}
			w.want(a, 202, "")
			w.gitlab.merge(1)
			if w.gitlab.files[tt.want] == "" {
				t.Errorf("the file is not at %s", tt.want)
			}
			if tt.want != redisFile && !strings.Contains(kinds, "tiny: 64 MiB.") {
				t.Errorf("the plan is not described: %s", kinds)
			}
		})
	}
}

// What was decided for a Capacity stays, whatever the configuration says later. Without the placement a server
// leaves the Capacity to one that has it.
func TestOfferingIsChanged(t *testing.T) {
	w := newPlacementWorld(t)
	uid := func() string { return w.query("SELECT uid FROM capacity WHERE kind = 'redis' AND ended_at IS NULL") }
	// Accepted, and not delivered yet.
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			return 500
		}
		return 0
	}, nil)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)

	w.offers(strings.ReplaceAll(localB, v1, v2), attachmentInB)
	w.deliver(1)
	w.gitlab.merge(1)
	file := w.gitlab.files[redisInB]
	for _, want := range []string{`"memoryMiB": 64`, `"storageMiB": 256`, `"targetRevision": "` + v1 + `"`, `"project": "a2p-local-b"`, `"uid": "` + uid() + `"`} {
		if !strings.Contains(file, want) {
			t.Errorf("no %s in %s", want, file)
		}
	}
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createTiny, `"x"`, `"y"`, 1), 2), 200, "invalid_parameters")
	w.follow()
	s := w.installedIn("local-b", 2)
	a := s.read("ready observed")
	if strings.Contains(a.raw, "local-b") || !strings.Contains(a.raw, `"host":"redis.a2p-redis-x.svc"`) {
		t.Errorf("the agent reads %s", a.raw)
	}
	w.want(w.send("alice", http.MethodPut, redisX, `{"parameters":{"plan":"tiny"}}`, 3), 200, "no_change")

	w.offers("", "")
	writes, before := w.writes(), w.query("SELECT observation::text FROM capacity")
	for _, a := range []reply{
		w.send("alice", http.MethodPost, redisX+"/release", "", 4), w.send("alice", http.MethodPost, capacities, createRedis, 5),
		w.send("alice", http.MethodPut, redisX, `{"parameters":{"plan":"tiny"}}`, 6),
	} {
		w.want(a, 503, "upstream_unavailable")
	}
	w.observe()
	if after := w.query("SELECT observation::text FROM capacity"); after != before {
		t.Errorf("a server without the placement recorded %s, before %s", after, before)
	}
	w.wantWrites(writes)

	w.offers(localB, attachmentInB)
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 7), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.delivers(applicationPath(parentOfB), "a2p-redis-x", w.gitlab.head, "")
	s.read("releasing awaiting_provider")
	w.kube.edit(func() { delete(w.kube.objects, s.object()) })
	s.namespace("")
	w.wantSeen("released resources_gone ended", "succeeded, succeeded")
}

// An attachment is made where its service is, for that service alone, and a rotation does not change what the
// platform decided.
func TestAttachmentIsWhereItsServiceIs(t *testing.T) {
	w := newPlacementWorld(t)
	w.owns("alice", "namespace", "team-a", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createTiny, `"x"`, `"orders"`, 1), 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	service := w.query("SELECT uid FROM capacity WHERE name = 'orders'")
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	if file := w.gitlab.files[attachedInB]; !strings.Contains(file, `"serviceUid": "`+service+`"`) || !strings.Contains(file, `"targetRevision": "`+v1+`"`) {
		t.Fatalf("the attachment is %q", file)
	}

	w.offers(strings.ReplaceAll(localB, v1, v2), tinyInB+","+attachmentInB)
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(2), 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	if file := w.gitlab.files[attachedInB]; !strings.Contains(file, `"rotation": 2`) || !strings.Contains(file, `"serviceUid": "`+service+`"`) || !strings.Contains(file, `"targetRevision": "`+v1+`"`) {
		t.Errorf("after the rotation: %s", file)
	}
	w.want(w.send("alice", http.MethodPost, capacities+"/redis.orders/release", "", 4), 200, "in_use")

	// One to a service that the code offers has the files of before.
	w.owns("alice", "redis", "small", capacity.Parameters{"plan": "small"})
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"attachment","name":"y","parameters":{"service":"redis.small","namespace":"team-a","alias":"other","rotation":1}}`, 5), 202, "")
	w.gitlab.merge(4)
	if at := strings.Replace(attachmentFile, "x.json", "y.json", 1); w.gitlab.files[at] == "" || strings.Contains(w.gitlab.files[at], "Uid") {
		t.Errorf("the second one is %q", w.gitlab.files[at])
	}
}

// A name is that of one Capacity in all placements.
func TestNameInAnotherPlacement(t *testing.T) {
	w := newPlacementWorld(t)
	w.policy("bob", mayTiny)
	w.owns("alice", "redis", "x", capacity.Parameters{"plan": "small"})
	w.want(w.send("bob", http.MethodPost, capacities, createTiny, 1), 200, "name_unavailable")
	// A file that nobody made through the server.
	w.gitlab.edit(func() { w.gitlab.files["capacity/argocd/local-b/redis/y.json"] = "{}" })
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(createTiny, `"x"`, `"y"`, 1), 2), 200, "name_unavailable")
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createRedis, `"x"`, `"y"`, 1), 3), 200, "name_unavailable")
	w.wantWrites(0)
}

// Whatever goes wrong, an agent does not read where its Capacity is. The log has it.
func TestTroubleInAPlacement(t *testing.T) {
	w := newPlacementWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	s := w.placed("local-b")
	reads := func(what string) {
		t.Helper()
		before := len(w.logs.String())
		w.observe()
		a := w.get("alice", redisX)
		for _, secret := range []string{"local-b", v1, "gitlab.svc"} {
			if strings.Contains(a.raw, secret) {
				t.Errorf("%s: the agent reads %s", what, a.raw)
			}
		}
		if log := w.logs.String()[before:]; !strings.Contains(log, "local-b") && !strings.Contains(log, v1) && !strings.Contains(log, "gitlab.svc") {
			t.Errorf("%s: it is not in the log", what)
		}
	}
	reads("no Application of the placement")
	w.kube.fail(500)
	reads("no answer")
	w.kube.fail(0)
	refused := "application destination server and namespace do not match any of the allowed destinations in project 'a2p-local-b'"
	conditions := `[{"type":"InvalidSpecError","message":"` + refused + `"}]`
	w.kube.edit(func() {
		w.kube.objects[applicationPath(parentOfB)] = `{"status":{"conditions":` + conditions + `,"sync":{"revision":""}}}`
	})
	reads("the project refuses all of them")
	if a := w.get("alice", redisX); a.phase() != "failed execution_failed" {
		t.Errorf("an Application that Argo CD will never apply is %s", a.raw)
	}
	w.delivers(applicationPath(parentOfB), "a2p-redis-x", 2, "Synced")
	s.installed("Unknown", "Unknown", func(object string) string {
		return strings.Replace(object, `"status":{`, `"status":{"conditions":`+conditions+`,`, 1)
	})
	reads("the project refuses this one")
	for _, said := range []string{"unable to resolve '" + v1 + "' to a commit SHA", "failed to list refs: Get http://gitlab.gitlab.svc/root/a2p.git/info/refs: EOF"} {
		s.installed("Unknown", "Unknown", func(object string) string {
			return strings.Replace(object, `"status":{`, `"status":{"conditions":`+strings.Replace(conditions, refused, said, 1)+`,`, 1)
		})
		reads(said)
	}
}

// A name goes to somebody else, in another placement, only when what had it is gone where it was.
func TestNameLeavesAPlacement(t *testing.T) {
	w := newPlacementWorld(t)
	w.policy("bob", mayTiny)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	s := w.installedIn("local-b", 2)
	s.read("ready observed")
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 2), 202, "")
	w.gitlab.merge(2)
	w.kube.edit(func() { delete(w.kube.objects, s.object()) })
	s.namespace("")
	w.delivers(applicationPath("a2p-placement-local"), "a2p-redis-other", w.gitlab.head, "Synced")
	w.want(w.send("bob", http.MethodPost, capacities, createTiny, 3), 200, "name_unavailable") // the parent of local-b has not read it
	w.delivers(applicationPath(parentOfB), "a2p-redis-x", w.gitlab.head, "")
	w.want(w.send("bob", http.MethodPost, capacities, createTiny, 4), 202, "")
}

// The file of a Capacity has its id. One with another id is not of the Capacity, though the agent is the same.
func TestFileOfAnotherCapacity(t *testing.T) {
	w := newPlacementWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.installedIn("local-b", 2).read("ready observed")
	uid := w.query("SELECT uid FROM capacity")
	w.gitlab.edit(func() {
		w.gitlab.files[redisInB] = strings.Replace(w.gitlab.files[redisInB], uid, "cap-"+strings.Repeat("0", 32), 1)
	})
	w.observe()
	if a := w.get("alice", redisX); a.phase() == "ready observed" || a.capacity()["parameters"] != nil {
		t.Errorf("the agent reads %s", a.raw)
	}
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 2), 200, "not_found")
	w.owns("alice", "namespace", "team-a", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createAttachment, "redis.orders", "redis.x", 1), 3), 200, "invalid_parameters")
}

// Git alone gives back where each Capacity is, and its id: from a file on main, and from a merge request.
func TestImportOfPlacements(t *testing.T) {
	w := newPlacementWorld(t)
	w.policy("bob", mayTiny)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(createTiny, `"x"`, `"y"`, 1), 2), 202, "")
	recorded := func() string {
		return w.query("SELECT coalesce(string_agg(concat_ws(' ', name, uid, module, format, placement), ', ' ORDER BY name), '') FROM capacity")
	}
	before := recorded()
	places := w.query("SELECT string_agg(name, ' ' ORDER BY name) FROM placement")
	lose := func() {
		forget(w)
		storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM placement")
	}

	lose()
	w.wantLeft(w.taken())
	if after := recorded(); after != before || !strings.Contains(after, "argocd 2 local-b") || !strings.Contains(after, "argocd 2 local,") && !strings.HasSuffix(after, "argocd 2 local") {
		t.Errorf("the import recorded %s, before %s", after, before)
	}
	if after := w.query("SELECT string_agg(name, ' ' ORDER BY name) FROM placement"); after != places {
		t.Errorf("the import knows the placements %s, before %s", after, places)
	}
	w.follow()
	w.installedIn("local-b", 2).read("ready observed")

	// From the file alone, once the merge requests are lost: that of y was never merged.
	requests := w.gitlab.requests
	w.gitlab.edit(func() { w.gitlab.requests = nil })
	lose()
	w.wantLeft(w.taken())
	if after := recorded(); after != strings.Split(before, ", ")[0] {
		t.Errorf("from main, the import recorded %s, before %s", after, before)
	}
	w.gitlab.edit(func() { w.gitlab.requests = requests })

	// Two that have one id.
	const copied = "capacity/argocd/local/redis/z.json"
	w.gitlab.edit(func() {
		w.gitlab.files[copied] = strings.NewReplacer("a2p-redis-x", "a2p-redis-z", `"name": "x"`, `"name": "z"`).Replace(w.gitlab.files[redisInB])
	})
	lose()
	w.wantLeft(w.taken(), "redis.x of "+w.id("alice")+" and redis.z of "+w.id("alice")+" have one id, "+strings.Fields(before)[1])
	if after := recorded(); after != strings.Split(before, ", ")[1] {
		t.Errorf("with one id twice, the import recorded %s", after)
	}
	w.gitlab.edit(func() { delete(w.gitlab.files, copied) })

	// A server without the placement.
	lose()
	w.offers("", "")
	w.wantLeft(w.taken(), "redis.x has format 2 of the module argocd in the placement local-b, which this program and its configuration do not have", redisInB+" is on main")
	if after := recorded(); after != strings.Split(before, ", ")[1] {
		t.Errorf("without the placement, the import recorded %s", after)
	}
}

// What an import left out for its description comes with the next one, once that is right again.
func TestImportOnceItsRecordIsBack(t *testing.T) {
	w := newPlacementWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 2), 202, "")
	w.gitlab.merge(2)
	recorded := func() string {
		return w.query("SELECT (SELECT string_agg(uid, ' ') FROM capacity) || ' ' || (SELECT string_agg(action || ' ' || status, ', ' ORDER BY merge_request) FROM request)")
	}
	uid := w.query("SELECT uid FROM capacity")
	was := w.gitlab.requests[0].description
	describe := func(description string) { w.gitlab.edit(func() { w.gitlab.requests[0].description = description }) }

	forget(w)
	describe(strings.Replace(was, `"argocd"`, `"terraform"`, 1))
	w.wantLeft(w.taken(), "merge request 1: redis.x has format 2 of the module terraform in the placement local-b, which this program and its configuration do not have for this kind")
	if got := recorded(); got != uid+" release merged" {
		t.Errorf("without the creation: %s", got)
	}
	describe(was)
	w.wantLeft(w.taken())
	if got := recorded(); got != uid+" create superseded, release merged" {
		t.Errorf("with it: %s", got)
	}
}

// The merge request says where the Capacity is made: the owner decides that.
func TestRecordSaysWhere(t *testing.T) {
	w := newPlacementWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 1), 202, "")
	var branch fakeCommit
	for _, c := range w.gitlab.branches {
		branch = c
	}
	inCommit, ok := capacity.ParseCommitMessage(branch.message)
	inRequest, too := capacity.ParseDescription(w.gitlab.requests[0].description)
	want, _ := json.Marshal([]any{"argocd", "local-b", 2, w.query("SELECT uid FROM capacity")})
	got, _ := json.Marshal([]any{inCommit.Module, inCommit.Placement, inCommit.Format, inCommit.UID})
	if !ok || !too || string(got) != string(want) || !inCommit.Same(inRequest) {
		t.Errorf("the record is %s, want %s: %+v", got, want, inRequest)
	}
}
