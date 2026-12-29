package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// restorable are the tables of a backup that change after it.
var restorable = []string{"agent", "credential", "credential_use", "policy", "capacity", "request", "follower", "event", "placement"}

func (w *world) backup() {
	w.t.Helper()
	sql := "CREATE SCHEMA backup;"
	for _, table := range restorable {
		sql += fmt.Sprintf("CREATE TABLE backup.%s AS TABLE public.%[1]s;", table)
	}
	storetest.Exec(w.t, w.database.URL, sql)
}

func (w *world) restore() {
	w.t.Helper()
	sql := "SET session_replication_role = replica;" // no trigger, and no order between the tables
	for _, table := range restorable {
		sql += fmt.Sprintf("DELETE FROM public.%s; INSERT INTO public.%[1]s OVERRIDING SYSTEM VALUE TABLE backup.%[1]s;", table)
	}
	storetest.Exec(w.t, w.database.URL, sql)
}

// records is every row of the registry, without the place of the follower.
func (w *world) records() string {
	w.t.Helper()
	all := ""
	for _, table := range restorable {
		if table != "follower" {
			all += table + "\n" + w.query("SELECT coalesce(string_agg(r::text, E'\\n' ORDER BY r::text), '') FROM "+table+" r") + "\n"
		}
	}
	return all
}

func (w *world) importing(ctx context.Context, apply bool) (*store.Taken, error) {
	return Import(ctx, w.server.config, w.server.gitlab, w.server.modules, w.admin, w.named, apply)
}

// taken applies the import, after a look that must say the same and change nothing. A second one
// must find nothing.
func (w *world) taken() *store.Taken {
	w.t.Helper()
	before, place, writes := w.records(), w.place(), w.writes()
	look, err := w.importing(w.t.Context(), false)
	if err != nil {
		w.t.Fatal(err)
	}
	if w.records() != before || w.place() != place {
		w.t.Fatal("an import that was not applied changed the registry")
	}
	taken, err := w.importing(w.t.Context(), true)
	if err != nil {
		w.t.Fatal(err)
	}
	if len(look.Recorded) != len(taken.Recorded) || !slices.Equal(look.Left, taken.Left) {
		w.t.Fatalf("without --apply: %q, with it: %q", look, taken)
	}
	after := w.records()
	again, err := w.importing(w.t.Context(), true)
	if err != nil {
		w.t.Fatal(err)
	}
	if len(again.Recorded) != 0 || w.records() != after {
		w.t.Fatalf("the second import recorded %q", again.Recorded)
	}
	if w.writes() != writes {
		w.t.Error("the import wrote to GitLab")
	}
	return taken
}

// imported is the state of each request, in the order of the merge requests, with who decided.
func (w *world) imported() string {
	w.t.Helper()
	return w.query("SELECT string_agg(concat_ws(' ', status, reason, decided_by), ', ' ORDER BY merge_request, created_at) FROM request")
}

func (w *world) wantImported(want string) {
	w.t.Helper()
	if got := w.imported(); got != want {
		w.t.Fatalf("the requests are %q, want %q", got, want)
	}
}

// wantLeft fails unless the import left exactly what these say, in this order.
func (w *world) wantLeft(taken *store.Taken, want ...string) {
	w.t.Helper()
	if len(taken.Left) != len(want) {
		w.t.Fatalf("left %q, want %q", taken.Left, want)
	}
	for i := range want {
		if !strings.Contains(taken.Left[i], want[i]) {
			w.t.Errorf("left %q, want %q", taken.Left[i], want[i])
		}
	}
}

func parametersOf(t *testing.T, document string) capacity.Parameters {
	t.Helper()
	var p capacity.Parameters
	if err := json.Unmarshal([]byte(document), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// former makes a branch and a merge request as the server did before the registry, which knew its
// agents by their names, and returns its number.
func (w *world) former(agent, action, name, parameters string, n, k int) int {
	w.t.Helper()
	method, path, body := http.MethodPost, capacities, with(name, parameters)
	switch action {
	case capacity.Change:
		method, path, body = http.MethodPut, capacities+"/namespace."+name, `{"parameters":`+parameters+`}`
	case capacity.Release:
		path, body = capacities+"/namespace."+name+"/release", ""
	}
	r := capacity.Record{
		Capacity: "namespace." + name, Kind: "namespace", Name: name, Action: action, Agent: agent,
		Request: capacity.RequestDigest(agent, key(k)), Fingerprint: capacity.Fingerprint(method, path, []byte(body)),
	}
	c := fakeCommit{
		branch: fmt.Sprintf("a2p/namespace/%s/%d", name, n), message: r.CommitMessage(), action: map[string]string{"create": "create", "change": "update", "release": "delete"}[action],
		path: "terraform/platform/capacity/" + name + ".json",
	}
	if action != capacity.Release {
		r.Parameters = parametersOf(w.t, parameters)
		content, err := withModule("namespace").Render(name, agent, r.Parameters)
		if err != nil {
			w.t.Fatal(err)
		}
		c.message, c.content = r.CommitMessage(), string(content)
	}
	number := 0
	w.gitlab.edit(func() {
		w.gitlab.branches[c.branch] = c
		body, _ := json.Marshal(map[string]string{"source_branch": c.branch, "description": r.Description("")})
		if status, _ := w.gitlab.open(body); status != 201 {
			w.t.Fatalf("open: %d", status)
		}
		number = len(w.gitlab.requests)
	})
	return number
}

func TestUpgrade(t *testing.T) {
	w := newWorld(t)
	w.exec("DELETE FROM follower")
	w.exec("INSERT INTO follower VALUES (7, now())")
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.gitlab.merge(w.former("alice", "change", "team-a", `{"cpu_millicores":600,"memory_mib":512,"pods":5}`, 2, 2))
	w.state(w.former("bob", "create", "team-b", small, 1, 3), "closed")
	w.former("bob", "create", "team-c", small, 1, 4)
	w.gitlab.merge(w.former("bob", "create", "team-d", small, 1, 5))
	w.gitlab.merge(w.former("bob", "release", "team-d", "", 2, 6))
	w.gitlab.merge(w.former("alice", "create", "team-d", small, 3, 7)) // which bob's release made possible
	w.wantLeft(w.taken())
	w.wantImported("superseded owner, merged owner, rejected owner, submitted, superseded owner, merged owner, merged owner")

	if a, b := w.listed("alice"), w.listed("bob"); a != "team-a team-d" || b != "team-c" {
		t.Errorf("alice has %q, bob %q", a, b)
	}
	if got := w.query("SELECT string_agg(name || ' ' || (ended_at IS NULL), ', ' ORDER BY created_at) FROM capacity"); got != "team-a true, team-b false, team-c true, team-d false, team-d true" {
		t.Errorf("the Capacities are %q", got)
	}
	if got := w.query(`SELECT string_agg(DISTINCT concat_ws(' ', type, category, actor_type, actor_id = '` + w.database.AdminName + `'), ', ')
		FROM event WHERE type IN ('capacity.imported', 'request.imported', 'request.superseded', 'capacity.ended')`); got !=
		"capacity.ended lifecycle administrator t, capacity.imported administration administrator t, request.imported administration administrator t, request.superseded lifecycle administrator t" {
		t.Errorf("the events are %q", got)
	}
	// The digest has the name.
	writes := w.writes()
	a := w.create("alice", 1)
	w.want(a, 202, "")
	if !strings.Contains(a.raw, `"number":1,`) || w.writes() != writes {
		t.Errorf("the repeat got %s", a.raw)
	}
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", bigParameters), 3), 409, "idempotency_key_reused")
	w.want(w.get("bob", teamA), 200, "not_found")
	w.want(w.get("bob", capacities+"/namespace.team-b"), 200, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-a", small), 10), 200, "name_unavailable")

	// The follower goes on: from the last update that the import read, not from now.
	w.state(4, "closed")
	w.follow()
	w.follow()
	if lines := w.logs.lines(t, unknownLine); len(lines) != 0 {
		t.Errorf("log: %v", lines)
	}
	w.wantImported("superseded owner, merged owner, rejected owner, rejected owner, superseded owner, merged owner, merged owner")

	w.kube.provision("alice", "600m", "512Mi", "5")
	w.want(w.change("alice", 11), 202, "")
	w.gitlab.merge(8)
	w.follow()
	w.want(w.release("alice", 12), 202, "")
	w.gitlab.merge(9)
	w.follow()
	w.wantLeft(w.taken())
}

// A request of the former server whose merge request is lost is still found by its commit.
func TestFormerRequestOnMain(t *testing.T) {
	w := newWorld(t)
	w.former("alice", "create", "team-a", small, 1, 1)
	w.taken()
	w.gitlab.edit(func() { w.gitlab.push("a2p/namespace/team-a/1"); w.gitlab.requests = nil })
	w.wantLeft(w.taken())
	w.wantImported("merged")
}

const bigParameters = `{"cpu_millicores":1000,"memory_mib":1024,"pods":5}`

// A release that was imported says what is being removed.
func TestImportedRelease(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.gitlab.merge(w.former("alice", "release", "team-a", "", 2, 2))
	w.kube.provision("alice", "500m", "512Mi", "5")
	w.taken()
	if got := w.query("SELECT previous_parameters::text FROM request WHERE action = 'release'"); !strings.Contains(got, "500") {
		t.Errorf("the previous parameters are %s", got)
	}
	w.wantPhase("releasing awaiting_provider")
}

// All that is asked and decided after the backup is found again.
func TestImportAfterRestore(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.backup()
	w.gitlab.merge(1)
	w.follow()
	change := w.change("alice", 2) // merged, then changed again
	w.want(change, 202, "")
	creation := w.send("bob", http.MethodPost, capacities, with("team-b", small), 3)
	w.want(creation, 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-c", small), 4), 202, "")
	w.state(4, "closed")
	w.follow()
	before := w.imported()
	id := w.id("bob")
	w.restore()
	w.wantImported("submitted")

	w.wantLeft(w.taken())
	w.wantImported(before)
	if w.imported() != "merged owner, submitted, submitted, rejected owner" {
		t.Errorf("the requests are %q", w.imported())
	}
	if want := w.query("SELECT to_char((max(gitlab_updated_at) - interval '1 minute') AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS') FROM request"); w.place() != want {
		t.Errorf("the follower goes on from %s, want %s", w.place(), want)
	}
	w.observe()
	if w.id("bob") != id || w.listed("bob") != "team-b" || w.listed("alice") != "team-a" {
		t.Errorf("bob has %q, alice %q", w.listed("bob"), w.listed("alice"))
	}
	writes := w.writes()
	if a := w.change("alice", 2); a.raw != change.raw {
		t.Errorf("the repeat got %s, want %s", a.raw, change.raw)
	}
	if a := w.send("bob", http.MethodPost, capacities, with("team-b", small), 3); a.raw != creation.raw {
		t.Errorf("the repeat got %s, want %s", a.raw, creation.raw)
	}
	w.want(w.send("bob", http.MethodPost, capacities, with("team-c", small), 3), 409, "idempotency_key_reused")
	w.want(w.send("alice", http.MethodPost, capacities, with("team-b", small), 5), 200, "name_unavailable")
	w.want(w.create("bob", 6), 200, "name_unavailable")
	w.want(w.change("alice", 7), 200, "change_in_progress")
	if w.writes() != writes {
		t.Error("a refusal or a repeat wrote to GitLab")
	}
}

// What the backup has as queued had reached GitLab, or had not.
func TestImportOfQueued(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, "/merge_requests", 500), nil)
	for i, name := range []string{"team-a", "team-b", "team-c"} {
		w.want(w.send("bob", http.MethodPost, capacities, with(name, small), i+1), 503, "outcome_unknown")
	}
	w.gitlab.set(nil, nil)
	w.backup()
	w.exec("UPDATE request SET status = 'not_submitted' WHERE branch LIKE '%team-c%'")
	w.exec("UPDATE request SET lease_until = NULL")
	w.deliver(2)
	w.gitlab.merge(1)
	w.gitlab.edit(func() { w.gitlab.push(w.gitlab.requests[1].branch); w.gitlab.requests = w.gitlab.requests[:1] })
	w.restore()
	w.wantImported("queued, queued, queued")
	w.taken()
	w.wantImported("merged owner, merged, queued") // the second by hand, without a merge request
}

// GitLab was filled from a bundle, and the database is lost, not the agents.
func TestImportFromMain(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.gitlab.merge(w.former("bob", "create", "team-b", small, 1, 3))
	w.exec("DELETE FROM follower")
	w.gitlab.edit(func() {
		w.gitlab.requests = nil
		// by hand, without a record, and one that nobody made through the server
		w.gitlab.history = append(w.gitlab.history, fakeListed{"terraform/platform/capacity/team-a.json", sha(90), "chore: format", time.Time{}},
			fakeListed{"terraform/platform/capacity/team-x.json", sha(91), w.gitlab.history[0].message, time.Time{}}) // with the record of team-a
		w.gitlab.files["terraform/platform/capacity/team-x.json"] = "{}"
	})
	forget(w)
	w.exec("INSERT INTO follower VALUES (7, now())")
	w.wantLeft(w.taken(), "namespace.team-x: its file on main cannot be read, so nobody can use it: no valid owner", "namespace.team-x is on main, and no commit there that the server made")
	w.wantImported("merged, merged")
	if a, b := w.listed("alice"), w.listed("bob"); a != "team-a" || b != "team-b" {
		t.Errorf("alice has %q, bob %q", a, b)
	}
	writes := w.writes()
	w.want(w.change("alice", 2), 503, "outcome_unknown") // no number, so no receipt
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 3), 503, "outcome_unknown")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-x", small), 5), 200, "name_unavailable")
	if w.writes() != writes {
		t.Error("a repeat wrote to GitLab")
	}
	w.want(w.release("alice", 6), 202, "")
}

// forget loses all requests, and no agent.
func forget(w *world) {
	storetest.Exec(w.t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request; DELETE FROM capacity; DELETE FROM event")
}

func TestFilePutBack(t *testing.T) {
	const file = "terraform/platform/capacity/team-a.json"
	for _, other := range []string{"", "open", "merged"} {
		t.Run(other, func(t *testing.T) {
			w := newWorld(t)
			w.ready()
			w.follow()
			content := ""
			w.gitlab.edit(func() { content = w.gitlab.files[file]; delete(w.gitlab.files, file) })
			w.kube.remove()
			// alice's own request ends the former Capacity.
			w.want(w.create("bob", 2), 202, "")
			if other == "" {
				w.state(2, "closed")
			}
			if other == "merged" {
				w.gitlab.merge(2)
			}
			w.follow()
			former := func() {
				t.Helper()
				w.observe()
				if a := w.get("alice", teamA); a.phase() != "released resources_gone" {
					t.Errorf("alice sees %s", a.raw)
				}
				w.want(w.change("alice", 5), 200, "already_released")
			}
			former()
			w.gitlab.edit(func() {
				w.gitlab.files[file] = content
				w.gitlab.history = append(w.gitlab.history, fakeListed{file, sha(50), "Revert \"chore: by hand\"", time.Time{}})
			})
			taken := w.taken()
			if other != "" {
				if other == "open" {
					w.wantLeft(taken, "namespace.team-a: its file on main is of alice, and the name belongs to bob")
				}
				if len(taken.Recorded) != 0 {
					t.Errorf("recorded %q", taken.Recorded)
				}
				former()
				return
			}
			w.wantLeft(taken)
			w.want(w.get("alice", teamA), 200, "")
			w.want(w.change("alice", 3), 202, "")
			w.gitlab.merge(3)
			w.follow()
			w.want(w.release("alice", 4), 202, "")
		})
	}
}

// A request that never got its merge request, or whose merge request was closed, is on main after
// all: somebody pushed its branch.
func TestOnMainAfterAll(t *testing.T) {
	for _, status := range []string{"rejected", "not_submitted"} {
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.state(1, "closed")
		w.follow()
		w.exec("UPDATE request SET status = $1", status)
		if status == "not_submitted" { // which frees the key
			w.want(w.create("alice", 1), 202, "")
			w.state(2, "closed")
			w.follow()
		}
		w.gitlab.edit(func() { w.gitlab.push(w.gitlab.requests[0].branch) })
		w.wantLeft(w.taken())
		if got := w.query("SELECT status || ' ' || merged_sha FROM request ORDER BY created_at LIMIT 1"); got != "merged "+sha(2) {
			t.Errorf("%s: %s", status, got)
		}
		if w.listed("alice") != "team-a" {
			t.Errorf("%s: alice has %q", status, w.listed("alice"))
		}
	}
}

func TestAgentNewerThanBackup(t *testing.T) {
	w := newWorld(t)
	w.backup()
	for _, name := range []string{"carol", "dave"} {
		if _, err := store.ImportAgents(t.Context(), w.admin, []store.FormerAgent{{
			Name: name, Profile: profiles.URL + "/" + name, TokenSHA256: [32]byte{name[0]}, Policy: parsePolicy(t, unlimited),
		}}); err != nil {
			t.Fatal(err)
		}
	}
	w.exec("UPDATE credential SET digest = decode($1, 'hex') WHERE agent_id = $2", digestOf("token-carol"), w.id("carol"))
	w.exec("UPDATE credential SET digest = decode($1, 'hex') WHERE agent_id = $2", digestOf("token-dave"), w.id("dave"))
	w.want(w.create("carol", 1), 202, "")
	w.want(w.send("dave", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.gitlab.merge(1)
	carol, dave := w.id("carol"), w.id("dave")
	w.restore()
	// The administrator made another carol already.
	other, _, err := store.CreateAgent(t.Context(), w.admin, store.Agent{Name: "carol", Owner: "x", Profile: "https://x.example/", Policy: parsePolicy(t, unlimited)})
	if err != nil {
		t.Fatal(err)
	}
	w.former("dave", "create", "team-c", small, 1, 3) // by the name of an agent that only a later record brings back
	w.gitlab.edit(func() { slices.Reverse(w.gitlab.requests) })
	// What says whether another dave was there before is lost.
	if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), "--agent dave="+dave) {
		t.Errorf("error = %v", err)
	}
	w.named = map[string]string{"dave": dave}
	taken := w.taken()
	recovered := "recovered-" + carol[4:12]
	if !strings.Contains(strings.Join(taken.Recorded, "\n"), "agent "+carol+": again as "+recovered+", suspended") {
		t.Errorf("recorded %q", taken.Recorded)
	}
	if w.id(recovered) != carol || w.id("dave") != dave || w.id("carol") != other.ID {
		t.Error("the ids changed")
	}
	if got := w.query("SELECT string_agg(agent_id, ' ' ORDER BY created_at) FROM capacity"); got != carol+" "+dave+" "+dave {
		t.Errorf("the owners are %s", got)
	}
	r, err := store.InspectAgent(t.Context(), w.admin, dave)
	if err != nil || r.Status != store.Suspended || r.Owner != "unknown" || r.Profile != "" || r.Policy != nil || len(r.Credentials) != 0 || len(r.Events) == 0 || r.Events[0].Type != store.AgentImported {
		t.Errorf("%+v, %v", r, err)
	}
	if err := store.SetAgentStatus(t.Context(), w.admin, "dave", store.Active); err == nil {
		t.Error("an agent without a policy was reactivated")
	}
	w.want(w.get("dave", capacities), 401, "unauthorized")
	profile := profiles.URL + "/dave"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "dave", store.AgentChanges{Profile: &profile, Policy: parsePolicy(t, unlimited)}); err != nil {
		t.Fatal(err)
	}
	w.status("dave", store.Active)
}

func TestUnknownNameStopsTheImport(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.former("erin", "create", "team-b", small, 1, 2)
	before := w.records()
	if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), `merge request 2: its record names the agent "erin"`) {
		t.Errorf("error = %v", err)
	}
	if w.records() != before {
		t.Error("the import recorded a part")
	}
}

// Nobody but the server gives a Capacity to an agent, whatever they write in GitLab.
func TestWhoIsBelieved(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "") // whose description is altered while the registry has it
	w.gitlab.merge(1)
	w.follow()
	w.backup()
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "") // altered after the backup
	w.gitlab.merge(2)
	w.want(w.send("bob", http.MethodPost, capacities, with("team-c", small), 3), 202, "") // the commit too, in an additional one
	w.want(w.send("bob", http.MethodPost, capacities, with("team-d", small), 4), 202, "") // of another account
	w.want(w.send("bob", http.MethodPost, capacities, with("team-e", small), 5), 202, "") // sent to another branch
	w.want(w.send("bob", http.MethodPost, capacities, with("team-f", small), 6), 202, "") // the record of another branch
	w.want(w.send("bob", http.MethodPost, capacities, with("team-g", small), 7), 202, "") // no record
	w.former("bob", "create", "team-h", small, 1, 8)                                      // the record of another name
	w.former("bob", "create", "team-i", small, 2, 9)                                      // that of merge request 10 again
	w.former("bob", "create", "team-i", small, 1, 9)
	w.gitlab.merge(4)
	as := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, w.id("bob"), w.id("alice")), `"agent":"bob"`, `"agent":"alice"`)
	}
	w.gitlab.edit(func() {
		all := w.gitlab.requests
		all[0].description = strings.ReplaceAll(all[0].description, w.id("alice"), w.id("bob"))
		all[1].description = as(all[1].description)
		all[2].description = as(all[2].description)
		all[2].commits = append(all[2].commits, as(all[2].commits[0]))
		all[3].author = "mallory"
		all[4].target = "other"
		other := "req-" + strings.Repeat("0", 32)
		all[5].description = strings.ReplaceAll(all[5].description, all[5].branch[len("a2p/namespace/team-f/"):], other)
		all[5].commits[0] = strings.ReplaceAll(all[5].commits[0], all[5].branch[len("a2p/namespace/team-f/"):], other)
		all[7].description, all[7].commits = strings.ReplaceAll(all[7].description, "team-h", "team-j"), []string{strings.ReplaceAll(all[7].commits[0], "team-h", "team-j")}
		all[6].description = "x"
	})
	w.restore()
	taken := w.taken()
	w.wantLeft(taken,
		"merge request 5 is not one of the server into main",
		"merge request 2: its description does not have the record of its commit",
		"merge request 3: its description does not have the record of its commit",
		"merge request 6: its description has no record of a request for its branch",
		"merge request 7: its description has no record of a request for its branch",
		"merge request 8: its description has no record of a request for its branch",
		"namespace.team-d is on main, and no commit there that the server made",
		"merge request 10: has the record of request")
	// team-b by its commit on main, which nobody altered, with the number of its merge request.
	w.wantImported("merged owner, merged owner, submitted")
	if got := w.query("SELECT string_agg(c.name || ' ' || a.name, ', ' ORDER BY c.name) FROM capacity c JOIN agent a ON a.id = c.agent_id"); got != "team-a alice, team-b bob, team-i bob" {
		t.Errorf("the owners are %q", got)
	}
}

// The server had another account, or another project, before.
func TestFormerAccountAndProject(t *testing.T) {
	w := newWorld(t)
	for i, name := range []string{"team-a", "team-b", "team-c", "team-d"} {
		w.want(w.send("bob", http.MethodPost, capacities, with(name, small), i+1), 202, "")
	}
	w.gitlab.edit(func() { w.gitlab.requests[0].author = "former" })
	w.gitlab.merge(1)
	w.exec("UPDATE request SET project_id = 3, merge_request = 40 + merge_request, gitlab_updated_at = '2030-01-01' WHERE merge_request > 1")
	w.gitlab.merge(2)
	w.gitlab.edit(func() { w.gitlab.requests = w.gitlab.requests[:3] })
	w.wantLeft(w.taken())
	w.wantImported("merged owner, merged owner, submitted, rejected merge_request_gone")
	if n := w.query("SELECT count(*)::text FROM request WHERE gitlab_updated_at > '2029-01-01'"); n != "0" {
		t.Errorf("%s requests have the time of the other project", n)
	}
	if got := w.query("SELECT string_agg(project_id || ' ' || merge_request, ', ' ORDER BY created_at) FROM request"); got != "7 1, 7 2, 7 3, 7 44" {
		t.Errorf("the merge requests are %s", got)
	}
}

// What an account made that the server had before is taken with that account in the configuration.
func TestImportOfFormerAccount(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.gitlab.merge(1)
	w.gitlab.edit(func() { w.gitlab.requests[0].author = "former" })
	forget(w)
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made")
	w.wantImported("submitted")
	former := *w.server.config
	former.GitLab.Username = "former"
	if _, err := Import(t.Context(), &former, former.Project(), w.server.modules, w.admin, nil, true); err != nil {
		t.Fatal(err)
	}
	w.wantLeft(w.taken())
	w.wantImported("merged owner, submitted")
	if a, b := w.listed("alice"), w.listed("bob"); a != "team-a" || b != "team-b" {
		t.Errorf("alice has %q, bob %q", a, b)
	}
}

// Nothing that the registry has goes back to a former state of GitLab.
func TestNothingGoesBack(t *testing.T) {
	w := newWorld(t)
	for i, name := range []string{"team-a", "team-b", "team-c"} {
		w.want(w.send("bob", http.MethodPost, capacities, with(name, small), i+1), 202, "")
	}
	w.gitlab.merge(1)
	w.state(2, "closed")
	w.follow()
	before := w.records()
	w.gitlab.edit(func() { // GitLab from an older backup
		for _, m := range w.gitlab.requests[:2] {
			m.state, m.shown, m.updated, m.merged = "opened", "opened", m.created, time.Time{}
		}
	})
	if taken := w.taken(); len(taken.Recorded)+len(taken.Left) != 0 || w.records() != before {
		t.Errorf("%+v", taken)
	}
}

// The servers were started before the import, and gave a name away; or a request was opened again.
func TestImportedLate(t *testing.T) {
	w := newWorld(t)
	w.backup()
	w.want(w.create("alice", 1), 202, "") // 1, open
	w.restore()
	w.want(w.create("bob", 2), 202, "") // 2, has the name now
	taken := w.taken()
	w.wantLeft(taken, "merge request 1: its create of namespace.team-a by alice is open, and recorded as rejected: name_unavailable")
	w.wantImported("rejected name_unavailable, submitted")
	if w.listed("alice") != "" || w.listed("bob") != "team-a" {
		t.Error("the name changed its owner")
	}
	// Once bob's is closed, alice's takes the place when it is updated or imported again.
	w.state(2, "closed")
	w.follow()
	w.taken()
	w.wantImported("submitted, rejected owner")

	// 1 is closed, 3 by bob is merged, 1 is opened again, all after the backup.
	w = newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.backup()
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	w.state(1, "opened")
	w.restore()
	taken = w.taken()
	w.wantLeft(taken, "its create of namespace.team-a by alice is open in GitLab, and recorded as rejected: a later request has its place")
	w.wantImported("rejected name_unavailable, merged owner")
	if w.listed("bob") != "team-a" {
		t.Errorf("bob has %q", w.listed("bob"))
	}
}

// 1 is closed, 2 by bob is closed, 1 is opened again, all after the backup.
func TestImportOfReopened(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.backup()
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.state(2, "closed")
	w.state(1, "opened")
	w.restore()
	w.wantLeft(w.taken())
	w.wantImported("submitted, rejected owner")
	if w.listed("alice") != "team-a" {
		t.Errorf("alice has %q", w.listed("alice"))
	}
}

// A server that was started before the import gave the same key a second request.
func TestImportOfRepeatedKey(t *testing.T) {
	w := newWorld(t)
	w.backup()
	w.want(w.create("alice", 1), 202, "")
	w.restore()
	second := w.create("alice", 1)
	w.want(second, 202, "")
	w.wantLeft(w.taken(), "merge request 1: its create of namespace.team-a by alice is open, and recorded as rejected")
	if a := w.create("alice", 1); a.raw != second.raw {
		t.Errorf("the repeat got %s, want %s", a.raw, second.raw)
	}
}

// GitLab lost the merge requests, and the name was released and requested by another agent since
// the backup.
func TestImportOfNextOwner(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.gitlab.merge(w.former("alice", "release", "team-a", "", 2, 2))
	w.taken()
	w.gitlab.merge(w.former("bob", "create", "team-a", small, 3, 3))
	w.gitlab.edit(func() { w.gitlab.requests = nil })
	w.wantLeft(w.taken())
	if a, b := w.listed("alice"), w.listed("bob"); a != "" || b != "team-a" {
		t.Errorf("alice has %q, bob %q", a, b)
	}
}

// A server that runs records a request after the import read the registry.
func TestImportWhileServing(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	first := true
	w.gitlab.set(func(r *http.Request) int {
		if r.URL.Query().Get("order_by") == "created_at" && first {
			first = false
			w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
		}
		return 0
	}, nil)
	if taken, err := w.importing(t.Context(), true); err != nil || len(taken.Recorded)+len(taken.Left) != 0 {
		t.Errorf("%+v, %v", taken, err)
	}
	w.gitlab.set(nil, nil)

	// And one that writes while the import would: the import waits for it.
	tx, err := w.server.database.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT FROM capacity FOR NO KEY UPDATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		_, err := w.importing(t.Context(), true)
		done <- err
	}()
	waiting := "SELECT count(*)::text FROM pg_locks WHERE NOT granted AND relation = 'capacity'::regclass AND mode = 'ExclusiveLock'"
	for start := time.Now(); w.query(waiting) == "0"; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 4*time.Second {
			t.Fatal("the import does not wait for the server")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// Two changes of a Capacity are open, since the owner opened the first again. The later one counts,
// known or not.
func TestTwoOpenChanges(t *testing.T) {
	for _, known := range []int{0, 1, 2, 3} { // how many the backup has; 0: the first and the last
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		w.gitlab.merge(1)
		w.follow()
		if known <= 1 {
			w.backup()
		}
		w.want(w.change("alice", 2), 202, "")
		if known == 2 {
			w.backup()
		}
		w.state(2, "closed")
		w.follow()
		if known == 0 {
			w.restore()
		}
		w.want(w.release("alice", 3), 202, "")
		if known == 3 {
			w.backup()
		}
		w.state(2, "opened")
		if known != 0 {
			w.restore()
		}
		left := map[int][]string{
			0: {"merge request 2: its change of namespace.team-a by alice is open, and recorded as rejected: change_in_progress"},
			1: {"is open in GitLab, and recorded as rejected: a later request has its place"},
			2: {"is open in GitLab, and recorded as rejected: a later request has its place"},
			3: {"another request or agent has the place"},
		}[known]
		w.wantLeft(w.taken(), left...)
		if got := w.query("SELECT string_agg(status, ' ' ORDER BY merge_request) FROM request"); got != "merged rejected submitted" {
			t.Errorf("%d known: %s", known, got)
		}
	}
}

// Whatever call to GitLab fails, whatever record the database refuses, and whenever the import is
// killed, the registry is as before, and the next import does all of it.
func TestImportInterrupted(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.backup()
	w.gitlab.merge(1)
	w.follow()
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(w.former("bob", "create", "team-b", small, 1, 3))
	w.gitlab.merge(w.former("bob", "create", "team-c", small, 1, 4))
	w.restore()
	w.gitlab.edit(func() { w.gitlab.requests = w.gitlab.requests[:3] }) // team-c is only on main
	before := w.records()

	calls := 0
	for fail := 1; ; fail++ {
		calls = 0
		w.gitlab.set(func(*http.Request) int {
			if calls++; calls == fail {
				return 500
			}
			return 0
		}, nil)
		if _, err := w.importing(t.Context(), false); err == nil {
			break
		} else if strings.Contains(err.Error(), "gitlab-secret") || !strings.Contains(err.Error(), "/api/v4/") {
			t.Errorf("error = %v", err)
		}
		if _, err := w.importing(t.Context(), true); err != nil {
			t.Errorf("the calls after a failure: %v", err) // calls went past fail
		}
		w.restoreTo(before)
	}
	w.gitlab.set(nil, nil)
	if calls < 8 {
		t.Errorf("only %d calls were made to fail", calls)
	}

	for _, refused := range []string{
		"ALTER TABLE event ADD CONSTRAINT refused CHECK (type <> 'request.imported') NOT VALID; ALTER TABLE follower ADD CONSTRAINT refused CHECK (true)",
		"ALTER TABLE follower ADD CONSTRAINT refused CHECK (since < '2020-01-01') NOT VALID; ALTER TABLE event ADD CONSTRAINT refused CHECK (true)", // the last write
	} {
		w.exec(refused)
		if _, err := w.importing(t.Context(), true); err == nil {
			t.Error("no error")
		}
		w.exec("ALTER TABLE event DROP CONSTRAINT refused; ALTER TABLE follower DROP CONSTRAINT refused")
		if w.records() != before {
			t.Fatal("the import recorded a part")
		}
	}

	// Killed while it writes: its last write waits for a lock that this holds.
	w.exec(`CREATE FUNCTION wait() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(99); RETURN NEW; END $$;
		CREATE TRIGGER wait BEFORE INSERT ON follower FOR EACH ROW EXECUTE FUNCTION wait()`)
	tx, err := w.admin.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(99)"); err != nil {
		t.Fatal(err)
	}
	ctx, kill := context.WithCancel(t.Context())
	done := make(chan error)
	go func() {
		_, err := w.importing(ctx, true)
		done <- err
	}()
	waiting := "SELECT count(*)::text FROM pg_locks WHERE NOT granted AND locktype = 'advisory' AND pid IN (SELECT pid FROM pg_locks WHERE relation = 'follower'::regclass)"
	for start := time.Now(); w.query(waiting) == "0"; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 4*time.Second {
			t.Fatal("the import does not reach the place of the follower")
		}
	}
	kill()
	if err := <-done; err == nil {
		t.Error("no error")
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.records() != before {
		t.Fatal("the import recorded a part")
	}
	w.wantLeft(w.taken())
	w.wantImported("merged owner, submitted, merged owner, merged")
}

func (w *world) restoreTo(records string) {
	w.t.Helper()
	w.restore()
	if w.records() != records {
		w.t.Fatal("the backup was not restored")
	}
}

// Whoever has the server's password writes a request of a kind that nobody knows.
func TestImportOfForgedKind(t *testing.T) {
	w := newWorld(t)
	alice := w.id("alice")
	for _, sql := range []string{
		"INSERT INTO capacity (uid, kind, name, agent_id) VALUES ('cap-x', 'invented', 'x', '" + alice + "')",
		"INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch, project_id) VALUES ('req-x', 'cap-x', '" + alice + "', '" + alice + "', 'release', 'queued', 'x', 7)",
	} {
		if _, err := w.server.database.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken(), `request req-x: this program does not know the kind "invented"`)
	if w.listed("bob") != "" || w.query("SELECT count(*)::text FROM request WHERE status = 'merged'") != "1" {
		t.Error("the others were not imported")
	}
}

// The server's role cannot do it, nor say that it was done.
func TestOnlyAnAdministratorImports(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	if _, err := Import(t.Context(), w.server.config, w.server.gitlab, w.server.modules, w.server.database, nil, true); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error = %v", err)
	}
	for _, event := range []string{"capacity.imported", "request.imported"} {
		for _, category := range []string{"administration", "lifecycle"} {
			if _, err := w.server.database.Exec(t.Context(), `INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source)
				VALUES ($1, $2, 'server', 'x', 'x', 'a2p')`, event, category); err == nil {
				t.Errorf("the server recorded %s as %s", event, category)
			}
		}
	}
}

// The server delivers a request while the import, which read that it has no merge request, goes on.
func TestImportOfWhatIsBeingDelivered(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	once := false
	w.gitlab.set(func(r *http.Request) int {
		if strings.HasSuffix(r.URL.Path, "/repository/tree") && !once { // after the merge requests
			once = true
			w.deliver(1)
		}
		return 0
	}, nil)
	if _, err := w.importing(t.Context(), true); err != nil || !once {
		t.Fatal(err)
	}
	w.gitlab.set(nil, nil)
	w.wantImported("submitted")
	w.want(w.create("bob", 2), 200, "name_unavailable")
}

// Somebody puts a commit that names alice on the branch of bob's request, and it is merged. Then the
// database is lost.
func TestForgedCommit(t *testing.T) {
	for _, how := range []string{"added", "added, with the file", "in its place", "from another branch"} {
		w := newWorld(t)
		w.want(w.create("bob", 1), 202, "")
		w.gitlab.edit(func() {
			m := w.gitlab.requests[0]
			original := m.commits[0]
			forged := strings.ReplaceAll(strings.ReplaceAll(m.commits[0], w.id("bob"), w.id("alice")), `"agent":"bob"`, `"agent":"alice"`)
			if !strings.HasPrefix(how, "added") {
				m.commits = nil
			}
			if how == "from another branch" {
				forged = strings.ReplaceAll(original, w.query("SELECT id FROM request"), "req-"+strings.Repeat("0", 32))
				m.description = strings.ReplaceAll(m.description, w.query("SELECT id FROM request"), "req-"+strings.Repeat("0", 32))
			}
			m.commits = append(m.commits, forged)
			b := w.gitlab.branches[m.branch]
			if how == "added, with the file" {
				b.content = strings.ReplaceAll(b.content, w.id("bob"), w.id("alice"))
			}
			b.message = forged
			w.gitlab.branches[m.branch] = b
		})
		w.gitlab.merge(1)
		forget(w)
		w.wantLeft(w.taken(), "merge request 1: its description ", "namespace.team-a is on main, and no commit there")
		if n := w.query("SELECT count(*)::text FROM capacity"); n != "0" {
			t.Errorf("%s: %s Capacities", how, n)
		}
		w.want(w.create("alice", 2), 200, "name_unavailable")
	}
}

func TestRenamedBeforeTheMergeRequest(t *testing.T) {
	w := waiting(t, capacity.Create)
	name := "carol"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Name: &name}); err != nil {
		t.Fatal(err)
	}
	w.deliver(1)
	storetest.Exec(t, w.database.URL, "SET session_replication_role = replica; DELETE FROM request; DELETE FROM capacity; DELETE FROM event WHERE category <> 'administration'")
	w.wantLeft(w.taken())
	w.wantImported("submitted")
	if got := w.listed("alice"); got != "team-a" { // by her token
		t.Errorf("carol lists %q", got)
	}
}

// A record from before the registry has only the name of its agent, which two agents had.
func TestNameOfTwoAgents(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	alice, bob := w.id("alice"), w.id("bob")
	stops := func(want string) {
		t.Helper()
		before := w.records()
		if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), want) || w.records() != before {
			t.Errorf("error = %v, want %s in it", err, want)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		if _, err := store.UpdateAgent(t.Context(), w.admin, from, store.AgentChanges{Name: &to}); err != nil {
			t.Fatal(err)
		}
	}
	rename("alice", "carol")
	stops(alice + ", now carol")
	rename("carol", "alice") // which settles it
	if _, err := w.importing(t.Context(), false); err != nil {
		t.Error(err)
	}
	rename("alice", "carol")
	rename("bob", "alice")
	stops(alice + ", now carol")
	if w.id("alice") != bob {
		t.Error("bob is not alice")
	}
	w.named = map[string]string{"alice": "agt-" + strings.Repeat("0", 32)}
	stops("there is no agent")
	w.named = map[string]string{"alice": alice}
	if _, err := w.importing(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if owner := w.query("SELECT agent_id FROM capacity WHERE name = 'team-a'"); owner != alice {
		t.Errorf("the owner is %s, want %s", owner, alice)
	}
}

// One record that the database would refuse does not stop the others.
func TestForgedParameters(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("bob", 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-c", small), 3), 202, "")
	w.gitlab.edit(func() {
		for i, forged := range [][2]string{{`"pods"`, `"PODS"`}, {`"pods":5`, `"pods":1000000000000000000`}} {
			m := w.gitlab.requests[i]
			m.commits[0], m.description = strings.ReplaceAll(m.commits[0], forged[0], forged[1]), strings.ReplaceAll(m.description, forged[0], forged[1])
		}
	})
	forget(w)
	w.wantLeft(w.taken(), "merge request 1: its description has no record", "merge request 2: its description has no record")
	w.wantImported("submitted")
}

// The database lacks the request whose file is on main, and has the Capacity that had the name
// before, which was released.
func TestImportAfterTheRelease(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.want(w.release("bob", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	storetest.Exec(t, w.database.URL, `SET session_replication_role = replica; DELETE FROM event WHERE agent_id = '`+w.id("alice")+`' AND request_id IS NOT NULL;
		DELETE FROM request WHERE agent_id = '`+w.id("alice")+`'; DELETE FROM capacity WHERE agent_id = '`+w.id("alice")+"'")
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantLeft(w.taken(), "merge request 1: its create of namespace.team-a by alice was merged, and is recorded as past")
	w.wantPhase("ready observed")
	w.want(w.release("bob", 4), 200, "already_released") // his own
	w.want(w.change("bob", 6), 200, "already_released")

	// Released, and put back by hand: it is the same Capacity still.
	w.want(w.release("alice", 5), 202, "")
	content := w.gitlab.files[teamAFile]
	w.gitlab.merge(4)
	w.follow()
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	if taken := w.taken(); len(taken.Recorded) != 0 || len(taken.Left) != 0 {
		t.Errorf("recorded %q, left %q", taken.Recorded, taken.Left)
	}
}
