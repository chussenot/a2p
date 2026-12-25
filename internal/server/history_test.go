package server

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

// Two agents want one name of two servers, while the owner merges, closes and opens again, and
// answers are lost. Whatever the order: GitLab gets each request once, the registry has what GitLab
// says, nobody but its owner can touch a file, and in the end the file has a living owner.
func TestHistories(t *testing.T) {
	// The later ones left a file on main without its owner before: a thousand others found no more.
	for _, seed := range []uint64{1, 2, 3, 4, 5, 6, 48, 62, 66, 93, 102, 196, 246, 292} {
		for _, observed := range []bool{false, true} {
			t.Run(fmt.Sprint(seed, observed), func(t *testing.T) {
				t.Parallel()
				history(t, seed, observed)
			})
		}
	}
}

func history(t *testing.T, seed uint64, observed bool) {
	w := newWorld(t)
	for _, agent := range []string{"alice", "bob"} {
		w.policy(agent, `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
	}
	second := w.start()
	r, now := rand.New(rand.NewPCG(seed, 1)), rand.New(rand.NewPCG(seed, 2))
	var done []string
	did := func(format string, args ...any) { done = append(done, fmt.Sprintf(format, args...)) }
	defer func() {
		if t.Failed() {
			t.Log(strings.Join(done, ", "))
		}
	}()
	// A file that names an agent is changed and removed for this one only.
	wantOwn := func(agent string, a reply) {
		t.Helper()
		if file, ok := w.gitlab.files[teamAFile]; ok && a.status == 202 && !strings.Contains(file, w.id(agent)) {
			t.Errorf("%s was let at the file of another: %s", agent, a.raw)
		}
	}
	deliver := func(s *Server) bool {
		w.expire()
		return s.deliverNext(t.Context())
	}
	for k := range 30 {
		if observed && now.IntN(3) == 0 {
			w.observe()
			did("observe")
		}
		agent, s := []string{"alice", "bob"}[r.IntN(2)], []*Server{w.server, second}[r.IntN(2)]
		switch op := r.IntN(12); op {
		case 0, 1, 2, 3, 4:
			switch r.IntN(6) {
			case 0:
				w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
			case 1:
				w.gitlab.set(nil, on(http.MethodPost, commitCall, cut))
			case 2:
				w.gitlab.set(nil, on(http.MethodPost, mergeRequestCall, cut))
			}
			var a reply
			switch op {
			case 3:
				a = send(s, requestOf(agent, http.MethodPut, teamA, strings.Replace(bigger, "1024", fmt.Sprint(1024+k), 1), key(k)))
				wantOwn(agent, a)
			case 4:
				a = send(s, requestOf(agent, http.MethodPost, teamA+"/release", "", key(k)))
				wantOwn(agent, a)
			default:
				a = send(s, requestOf(agent, http.MethodPost, capacities, createA, key(k)))
			}
			w.gitlab.set(nil, nil)
			did("%s %s: %d %s", agent, []string{"create", "create", "create", "change", "release"}[op], a.status, a.code())
		case 5, 6, 7, 8:
			if len(w.gitlab.requests) == 0 {
				continue
			}
			n := r.IntN(len(w.gitlab.requests)) + 1
			m := w.gitlab.requests[n-1]
			c := w.gitlab.branches[m.branch]
			_, onMain := w.gitlab.files[teamAFile]
			switch {
			case m.state == "opened" && op == 8:
				w.state(n, "closed")
				did("close %d", n)
			case m.state == "opened" && onMain == (c.action != "create"): // else GitLab sees a conflict
				w.gitlab.merge(n)
				did("merge %d", n)
			case m.state == "closed":
				w.state(n, "opened")
				did("open %d again", n)
			}
		case 9, 10:
			w.follow()
			did("follow")
		case 11:
			deliver(s)
			did("deliver")
		}
	}

	for deliver(w.server) {
	}
	w.follow()
	if observed {
		w.observe()
	}
	branches := map[string]bool{}
	for _, m := range w.gitlab.requests {
		if branches[m.branch] {
			t.Errorf("two merge requests for %s", m.branch)
		}
		branches[m.branch] = true
		want := map[string]string{"opened": "submitted", "merged": "merged", "closed": "rejected"}[m.state]
		got := w.query("SELECT status FROM request WHERE branch = $1", m.branch)
		conflict := w.query("SELECT count(*)::text FROM event e JOIN request r ON r.id = e.request_id WHERE r.branch = $1 AND e.type = 'request.conflict'", m.branch) != "0"
		if got != want && (want != "merged" || got != "superseded" && got != "succeeded" && got != "failed") && (want != "submitted" || got != "rejected" || !conflict) {
			t.Errorf("merge request %d is %s, and its request %s", m.number, m.state, got)
		}
	}
	if n := w.query("SELECT count(*)::text FROM request WHERE status = 'queued'"); n != "0" {
		t.Errorf("%s requests are queued", n)
	}

	wantOwner := func(when, orElse string) {
		t.Helper()
		if file, onMain := w.gitlab.files[teamAFile]; onMain {
			owner := w.query("SELECT coalesce((SELECT CASE WHEN " + orElse + " THEN '' ELSE agent_id END FROM capacity c WHERE ended_at IS NULL), 'nobody')")
			if !strings.Contains(file, owner) {
				t.Errorf("%s the living owner is %s, and the file is\n%s", when, owner, file)
			}
		}
	}
	wantOwner("while requests are open", "EXISTS (SELECT FROM request WHERE capacity_uid = c.uid AND action = 'create' AND status = 'submitted')")

	// The owner closes what is open.
	for _, m := range w.gitlab.requests {
		if m.state == "opened" {
			w.state(m.number, "closed")
		}
	}
	w.follow()
	if did("close all"); observed {
		w.observe()
	}
	wantOwner("at the end", "false")
	w.wantLeft(w.taken())
	wantOwner("after an import", "false")
}

// past is what an agent reads of its history of team-a, page by page.
func (w *world) past(agent, query string) (requests, events []map[string]any) {
	w.t.Helper()
	before := ""
	for {
		a := w.get(agent, teamA+"/history?"+query+before)
		w.want(a, 200, "")
		h := a.body["history"].(map[string]any)
		if requests == nil {
			for _, r := range h["requests"].([]any) {
				requests = append(requests, r.(map[string]any))
			}
		}
		for _, e := range h["events"].([]any) {
			events = append(events, e.(map[string]any))
		}
		next, more := h["next"]
		if !more {
			return requests, events
		}
		before = fmt.Sprintf("&before=%.0f", next)
	}
}

// Two agents have one name in turn.
func TestHistory(t *testing.T) {
	w := newWorld(t)
	path := teamA + "/history"
	w.want(w.get("alice", path), 200, "not_found")
	first := requestOf("alice", http.MethodPost, capacities, createA, key(1))
	first.Header.Set("Request-Id", "ticket-42")
	w.want(send(w.server, first), 202, "")
	w.want(w.get("bob", path), 200, "not_found") // the same as for what does not exist
	w.gitlab.merge(1)
	w.follow()
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.wantPhase("ready observed")
	w.kube.edit(func() { delete(w.kube.objects, quotaPath) })
	w.wantPhase("drifted differs_from_main")
	w.want(w.release("alice", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.kube.remove()
	w.wantPhase("released resources_gone")
	w.want(w.create("bob", 4), 202, "")
	name := "carol"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Name: &name}); err != nil {
		t.Fatal(err)
	}

	requests, events := w.past("alice", "") // by her token
	summary := ""
	for _, r := range requests {
		summary += fmt.Sprint(r["action"], " ", r["status"], " ", r["requested_by"], " ", r["change"].(map[string]any)["number"], " ", r["execution"].(map[string]any)["pipeline"], ", ")
	}
	if summary != "release succeeded agent 3 3, change succeeded agent 2 2, create succeeded agent 1 1, " {
		t.Errorf("the requests are %s", summary)
	}
	creation := requests[2]
	if creation["parameters"].(map[string]any)["cpu_millicores"] != 500.0 || creation["policy_version"] != 1.0 || creation["correlation_id"] != "ticket-42" ||
		requests[1]["previous_parameters"].(map[string]any)["cpu_millicores"] != 500.0 ||
		creation["change"].(map[string]any)["decided_at"] != "2026-12-24T10:02:00Z" ||
		creation["execution"].(map[string]any)["url"] != w.gitlab.URL+"/root/a2p/-/pipelines/1" {
		t.Errorf("the requests are %v", requests)
	}
	phases := ""
	for _, e := range slices.Backward(events) {
		if e["type"] == "capacity.phase_changed" {
			phases += fmt.Sprint(e["to"], " ")
		}
		if e["at"] == "" || e["source"] == "" {
			t.Errorf("event %v", e)
		}
	}
	if phases != "requested provisioning ready provisioning ready drifted releasing released " {
		t.Errorf("the phases are %s", phases)
	}
	if i := slices.IndexFunc(events, func(e map[string]any) bool { return e["resources"] != nil && e["conditions"] != nil }); i < 0 ||
		!strings.Contains(fmt.Sprint(events[i]["resources"]), "absent") {
		t.Errorf("no event says what was missing")
	}

	// Each reads its own part, and nobody learns who decided or what administrators did.
	his, hisEvents := w.past("bob", "")
	if len(his) != 1 || his[0]["status"] != "submitted" {
		t.Errorf("bob's requests are %v", his)
	}
	all := fmt.Sprint(events)
	for _, e := range hisEvents {
		if slices.ContainsFunc(events, func(her map[string]any) bool { return her["id"] == e["id"] }) || e["request"] != his[0]["id"] {
			t.Errorf("bob reads %v", e)
		}
	}
	for _, a := range []string{all, fmt.Sprint(requests), fmt.Sprint(hisEvents), fmt.Sprint(his)} {
		for _, secret := range []string{"owner", "agent.updated", "policy", w.id("bob"), "carol"} {
			if strings.Contains(strings.ReplaceAll(a, "policy_version", ""), secret) {
				t.Errorf("%q is in %s", secret, a)
			}
		}
	}

	// Page by page, while more happens.
	for _, limit := range []int{1, 2, 7, 100} {
		if _, paged := w.past("alice", fmt.Sprint("limit=", limit)); !reflect.DeepEqual(paged, events) {
			t.Errorf("by pages of %d: %d events, want %d", limit, len(paged), len(events))
		}
	}
	if _, more := w.get("alice", path+fmt.Sprint("?limit=", len(events))).body["history"].(map[string]any)["next"]; more {
		t.Error("a page that has all says that there are more")
	}
	page := w.get("bob", path+"?limit=2").body["history"].(map[string]any)
	w.state(4, "closed")
	w.follow()
	rest := w.get("bob", path+fmt.Sprintf("?before=%.0f", page["next"])).body["history"].(map[string]any)
	var got []map[string]any
	for _, e := range append(page["events"].([]any), rest["events"].([]any)...) {
		got = append(got, e.(map[string]any))
	}
	if !reflect.DeepEqual(got, hisEvents) {
		t.Errorf("while more happened: %v, want %v", got, hisEvents)
	}

	for _, query := range []string{"limit=0", "limit=101", "limit=x", "limit=", "before=0", "before=-1", "before=x"} {
		w.want(w.get("alice", path+"?"+query), 400, "invalid_request")
	}
	w.want(w.get("alice", capacities+"/namespace/history"), 200, "not_found")
}

// It is read from the registry alone, and does not need the Capacity, GitLab or its branches.
func TestHistoryWithoutGitLab(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.observe()
	before := w.get("alice", teamA+"/history").raw
	w.gitlab.Close()
	w.kube.Close()
	w.server = w.start()
	if after := w.get("alice", teamA+"/history").raw; after != before || !strings.Contains(after, "ready") {
		t.Errorf("after a restart %s, before %s", after, before)
	}
}

// What an administrator does with the registry is not for agents.
func TestHistoryAfterAnImport(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	forget(w)
	w.taken()
	w.wantPhase("ready observed")
	if n := w.query("SELECT count(*)::text FROM event WHERE category = 'administration' AND capacity_uid IS NOT NULL"); n == "0" {
		t.Error("the import is not recorded")
	}
	requests, events := w.past("alice", "")
	if all := fmt.Sprint(events); len(requests) != 1 || len(events) == 0 || strings.Contains(all, "import") {
		t.Errorf("alice reads %v, %s", requests, all)
	}
}

// Why nothing came of a request, which an inspection does not tell.
func TestHistoryOfWhatWasNeverSubmitted(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, commitCall, cut), nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = "{}" })
	w.gitlab.set(nil, nil)
	w.deliver(1)
	w.want(w.get("alice", teamA), 200, "not_found")
	requests, _ := w.past("alice", "")
	if len(requests) != 1 || requests[0]["status"] != "not_submitted" || requests[0]["reason"] != "main_changed" || requests[0]["change"] != nil {
		t.Errorf("the requests are %v", requests)
	}
}

// Histories with a provider, and with observations of two servers in the middle of which anything
// can happen: whatever the order, nothing that a request did is said to be by hand, nothing is
// concluded twice or without its merge, and in the end main, its owner and the phases agree.
func TestObservedHistories(t *testing.T) {
	seeds := []uint64{1, 2, 3, 4, 5, 6, 22, 25, 53, 63, 66, 116, 129, 133, 155, 278, 342}
	if s := os.Getenv("SEEDS"); s != "" { // others: SEEDS=from-to
		var from, to uint64
		if _, err := fmt.Sscanf(s, "%d-%d", &from, &to); err != nil {
			t.Fatal(err)
		}
		for seeds = nil; from <= to; from++ {
			seeds = append(seeds, from)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			observedHistory(t, seed)
		})
	}
}

func observedHistory(t *testing.T, seed uint64) {
	w := newWorld(t)
	for _, agent := range []string{"alice", "bob"} {
		w.policy(agent, `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
	}
	servers := []*Server{w.server, w.start()}
	r := rand.New(rand.NewPCG(seed, 7))
	var done []string
	did := func(format string, args ...any) { done = append(done, fmt.Sprintf(format, args...)) }
	defer func() {
		if t.Failed() {
			t.Log(strings.Join(done, ", "))
			t.Log(w.query("SELECT coalesce(string_agg(concat_ws(' ', id, type, right(request_id, 4), right(capacity_uid, 4), previous_state, new_state, data->>'reason'), E'\\n' ORDER BY id), '') FROM event WHERE category <> 'administration'"))
		}
	}()
	k := capacity.Lookup("namespace")
	apply := func() { // Terraform brings the cluster to main
		var content string
		var there bool
		w.gitlab.edit(func() {
			for i := range w.gitlab.pipelines {
				w.gitlab.pipelines[i].job = "success"
			}
			content, there = w.gitlab.files[teamAFile]
		})
		if !there {
			w.kube.remove()
			return
		}
		owner, p, err := k.Parse("team-a", []byte(content))
		if err != nil {
			t.Error(err)
			return
		}
		w.kube.provision(owner, fmt.Sprint(p["cpu_millicores"], "m"), fmt.Sprint(p["memory_mib"], "Mi"), fmt.Sprint(p["pods"]))
	}
	matches := func() bool {
		content, there := w.gitlab.files[teamAFile]
		if !there {
			return false
		}
		_, p, _ := k.Parse("team-a", []byte(content))
		return strings.Contains(w.kube.objects[quotaPath], fmt.Sprintf(`"requests.memory":"%vMi"`, p["memory_mib"]))
	}
	w.gitlab.apply = "pending"
	owner := func() {
		if len(w.gitlab.requests) == 0 {
			return
		}
		n := r.IntN(len(w.gitlab.requests)) + 1
		m := w.gitlab.requests[n-1]
		c := w.gitlab.branches[m.branch]
		file, onMain := w.gitlab.files[teamAFile]
		switch {
		case m.state == "opened" && r.IntN(4) == 0:
			w.state(n, "closed")
			did("close %d", n)
		case m.state == "opened" && onMain == (c.action != "create") &&
			(!onMain || strings.Contains(file, w.query("SELECT agent_id FROM request WHERE branch = $1", m.branch))): // else GitLab sees a conflict
			w.gitlab.merge(n)
			did("merge %d (%s)", n, c.action)
		case m.state == "closed":
			w.state(n, "opened")
			did("open %d again", n)
		}
	}
	var observe func(s *Server, disturbed bool)
	observe = func(s *Server, disturbed bool) {
		w.exec("UPDATE capacity SET next_observation_at = now(), observation_lease_until = NULL WHERE next_observation_at IS NOT NULL")
		at, calls := 0, 0
		if disturbed {
			at = 1 + r.IntN(7)
		}
		hook := func(*http.Request) int {
			if calls++; calls == at {
				at = -1
				did("(in call %d:", calls)
				w.gitlab.set(nil, nil)
				for range 1 + r.IntN(3) {
					switch r.IntN(6) {
					case 0, 1, 2:
						owner()
					case 3:
						apply()
						did("apply")
					case 4:
						w.follow()
						did("follow")
					case 5:
						did("other observes")
						observe(servers[1], false)
					}
				}
				did(")")
			}
			return 0
		}
		if disturbed {
			if r.IntN(2) == 0 {
				w.gitlab.set(hook, nil)
			} else {
				w.gitlab.set(nil, hook)
			}
		}
		for i := 0; i < 5; i++ {
			found, err := s.observeNext(t.Context())
			if err != nil {
				t.Error(err)
			}
			if !found {
				break
			}
		}
		w.gitlab.set(nil, nil)
		did("observed %v: %s", disturbed, w.query("SELECT coalesce(string_agg(concat_ws(' ', right(uid, 4), phase, reason, CASE WHEN ended_at IS NULL THEN 'living' END), '; ' ORDER BY created_at), '') FROM capacity"))
		if !disturbed && at == 0 && w.query("SELECT coalesce((SELECT phase FROM capacity WHERE ended_at IS NULL), '')") == "ready" && !matches() {
			t.Error("ready, and the resources do not match main")
		}
	}
	check := func(when string) {
		t.Helper()
		if n := w.events("desired_state.changed"); n != "0" {
			t.Fatalf("%s: %s changes by hand", when, n)
		}
		if n := w.query("SELECT count(*)::text FROM (SELECT FROM event WHERE type IN ('request.succeeded', 'request.failed') GROUP BY request_id, type HAVING count(*) > 1) x"); n != "0" {
			t.Fatalf("%s: concluded twice", when)
		}
		if n := w.query("SELECT count(*)::text FROM event e WHERE type = 'request.succeeded' AND NOT EXISTS (SELECT FROM event m WHERE m.request_id = e.request_id AND m.type = 'request.merged' AND m.id < e.id)"); n != "0" {
			t.Fatalf("%s: succeeded, not merged", when)
		}
		if n := w.query("SELECT count(*)::text FROM event WHERE type = 'capacity.phase_changed' AND previous_state = new_state AND data->>'reason' = data->>'previous_reason'"); n != "0" {
			t.Fatalf("%s: a transition to the same", when)
		}
	}
	for i := range 40 {
		agent := []string{"alice", "bob"}[r.IntN(2)]
		s := servers[r.IntN(2)]
		switch op := r.IntN(14); op {
		case 0, 1:
			a := send(s, requestOf(agent, http.MethodPost, capacities, createA, key(i)))
			did("%s create %d %s", agent, a.status, a.code())
		case 2:
			a := send(s, requestOf(agent, http.MethodPut, teamA, strings.Replace(bigger, "1024", fmt.Sprint(1024+i), 1), key(i)))
			did("%s change %d %s", agent, a.status, a.code())
		case 3:
			a := send(s, requestOf(agent, http.MethodPost, teamA+"/release", "", key(i)))
			did("%s release %d %s", agent, a.status, a.code())
		case 4, 5, 6:
			owner()
		case 7:
			w.follow()
			did("follow")
		case 8, 9:
			apply()
			did("apply")
		case 10, 11, 12:
			observe(s, true)
		case 13:
			observe(s, false)
		}
		check(fmt.Sprint("step ", i))
	}
	// Everything settles.
	for _, m := range w.gitlab.requests {
		if m.state == "opened" {
			w.state(m.number, "closed")
		}
	}
	did("close all")
	w.follow()
	apply()
	observe(servers[0], false)
	observe(servers[1], false)
	check("at the end")
	content, onMain := w.gitlab.files[teamAFile]
	living := w.query("SELECT coalesce((SELECT concat(agent_id, ' ', phase) FROM capacity WHERE ended_at IS NULL), 'none')")
	if onMain {
		owner, _, _ := k.Parse("team-a", []byte(content))
		if living != owner+" ready" {
			t.Errorf("at the end %q, the file is of %s", living, owner)
		}
	} else if living != "none" {
		t.Errorf("at the end %q lives, without a file or a resource", living)
	}
	if got := w.query(`SELECT coalesce(string_agg(concat(id, ' ', action, ' ', status), ', '), '') FROM request WHERE status IN ('merged', 'failed', 'queued', 'submitted')
		AND NOT EXISTS (SELECT FROM capacity WHERE uid = capacity_uid AND reason = 'place_taken')`); got != "" {
		t.Errorf("not concluded: %s", got)
	}
	if n := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NOT NULL AND phase NOT IN ('released', 'rejected')"); n != "0" {
		t.Errorf("%s ended with another phase", n)
	}
}
