package server

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
)

var memoryPattern = regexp.MustCompile(`"memory_mib":([0-9]+)`)

// As TestObservedHistories, with commits by hand, failures of GitLab and Kubernetes, leases that end in the
// middle, imports and losses. alice asks for even memory, bob for odd, so that none sees what is the other's.
// A2P_DISTURBED_SEEDS=1000-1500 looks for more.
func TestDisturbedHistories(t *testing.T) {
	from, to := 1000, 1025
	if s := os.Getenv("A2P_DISTURBED_SEEDS"); s != "" {
		if _, err := fmt.Sscanf(s, "%d-%d", &from, &to); err != nil {
			t.Fatal(err)
		}
	}
	for seed := from; seed <= to; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { t.Parallel(); disturbedHistory(t, uint64(seed)) })
	}
}

func disturbedHistory(t *testing.T, seed uint64) {
	w := newWorld(t)
	agents := []string{"alice", "bob"}
	ids := map[string]string{}
	for _, a := range agents {
		w.policy(a, `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
		ids[a] = w.id(a)
	}
	servers := []*Server{w.server, w.start()}
	r := rand.New(rand.NewPCG(seed, 11))
	var done []string
	did := func(f string, a ...any) { done = append(done, fmt.Sprintf(f, a...)) }
	defer func() {
		if t.Failed() {
			t.Log(strings.Join(done, "\n"))
			t.Log(w.query("SELECT coalesce(string_agg(concat_ws(' ', id, type, right(request_id, 4), right(capacity_uid, 4), previous_state, new_state, data->>'reason'), E'\\n' ORDER BY id), '') FROM event"))
		}
	}()
	k := capacity.Lookup("namespace")
	parse := func() (string, capacity.Parameters, bool) {
		content, there := w.gitlab.files[teamAFile]
		if !there {
			return "", nil, false
		}
		o, p, err := k.Parse("team-a", []byte(content))
		if err != nil {
			t.Error(err)
		}
		return o, p, true
	}
	apply := func() {
		var o string
		var p capacity.Parameters
		var there bool
		w.gitlab.edit(func() {
			for i := range w.gitlab.pipelines {
				w.gitlab.pipelines[i].job = "success"
			}
			o, p, there = parse()
		})
		if !there {
			w.kube.remove()
			return
		}
		w.kube.provision(o, fmt.Sprint(p["cpu_millicores"], "m"), fmt.Sprint(p["memory_mib"], "Mi"), fmt.Sprint(p["pods"]))
	}
	w.gitlab.apply = "pending"
	hand := map[string]bool{}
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
			(!onMain || strings.Contains(file, w.query("SELECT coalesce((SELECT agent_id FROM request WHERE branch = $1), 'x')", m.branch))):
			w.gitlab.merge(n)
			did("merge %d (%s)", n, c.action)
		case m.state == "closed":
			w.state(n, "opened")
			did("open %d again", n)
		}
	}
	byHand := func() {
		o, p, there := parse()
		if !there {
			return
		}
		content := ""
		if r.IntN(3) == 0 {
			p["pods"] = 6 + r.IntN(50)
			b, _ := k.Render("team-a", o, p)
			content = string(b)
		}
		w.byHand(content, "pending")
		hand[sha(w.gitlab.head)] = true
		did("by hand %s removed=%v", sha(w.gitlab.head)[36:], content == "")
	}
	var observe func(s *Server, disturbed bool)
	observe = func(s *Server, disturbed bool) {
		w.exec("UPDATE capacity SET next_observation_at = now(), observation_lease_until = NULL WHERE next_observation_at IS NOT NULL")
		at, calls := 0, 0
		if disturbed {
			at = 1 + r.IntN(8)
		}
		failing := 0
		hook := func(*http.Request) int {
			calls++
			if calls == at {
				at = -1
				did("(in call %d:", calls)
				w.gitlab.set(nil, nil)
				for range 1 + r.IntN(3) {
					switch r.IntN(9) {
					case 0, 1, 2:
						owner()
					case 3:
						apply()
						did("apply")
					case 4:
						w.follow()
						did("follow")
					case 5:
						did("lease over, other observes")
						observe(servers[1], false)
					case 6:
						byHand()
					case 7:
						failing = []int{500, 404, 403, cut}[r.IntN(4)]
						did("GitLab answers %d", failing)
					case 8:
						if _, err := w.importing(t.Context(), true); err != nil {
							t.Error(err)
						}
						did("import")
					}
				}
				did(")")
				return failing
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
		for range 6 {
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
	}
	check := func(when string) {
		t.Helper()
		if n := w.query("SELECT count(*)::text FROM (SELECT FROM event WHERE type = 'desired_state.changed' GROUP BY capacity_uid, new_state HAVING count(*) > 1) x"); n != "0" {
			t.Fatalf("%s: a change by hand twice", when)
		}
		for _, c := range strings.Fields(w.query("SELECT coalesce(string_agg(new_state, ' '), '') FROM event WHERE type = 'desired_state.changed'")) {
			if !hand[c] {
				t.Fatalf("%s: %s is not by hand", when, c)
			}
		}
		if n := w.query("SELECT count(*)::text FROM (SELECT FROM event WHERE type IN ('request.succeeded', 'request.failed') GROUP BY request_id, type HAVING count(*) > 1) x"); n != "0" {
			t.Fatalf("%s: concluded twice", when)
		}
		if n := w.query("SELECT count(*)::text FROM event WHERE type = 'capacity.phase_changed' AND previous_state = new_state AND data->>'reason' = data->>'previous_reason'"); n != "0" {
			t.Fatalf("%s: a transition to the same", when)
		}
		if got := w.query("SELECT coalesce(string_agg(phase, ' '), '') FROM capacity c WHERE phase = 'released' AND NOT EXISTS (SELECT FROM request WHERE capacity_uid = c.uid AND status IN ('merged', 'succeeded', 'failed', 'superseded'))"); got != "" {
			t.Fatalf("%s: released, never merged", when)
		}
		for _, a := range agents {
			g := w.get(a, teamA)
			if g.status != 200 {
				t.Fatalf("%s: %s", when, g.raw)
			}
			if m := memoryPattern.FindStringSubmatch(g.raw); m != nil && (strings.ContainsAny(m[1][len(m[1])-1:], "02468")) != (a == "alice") {
				t.Fatalf("%s: %s sees the parameters of the other: %s", when, a, g.raw)
			}
			ended := w.query("SELECT coalesce((SELECT (ended_at IS NOT NULL)::text FROM capacity c WHERE agent_id = $1 AND EXISTS (SELECT FROM request WHERE capacity_uid = c.uid AND status <> 'not_submitted') ORDER BY coalesce(ended_at, 'infinity') DESC LIMIT 1), 'none')", ids[a])
			if ph := fmt.Sprint(g.capacity()["phase"]); ended == "true" && ph != "released" && ph != "rejected" && ph != "unknown" {
				t.Fatalf("%s: %s has an ended one that is %s", when, a, g.phase())
			}
		}
	}
	for i := range 50 {
		n := r.IntN(2)
		agent := agents[n]
		s := servers[r.IntN(2)]
		switch op := r.IntN(18); op {
		case 0, 1:
			a := send(s, requestOf(agent, http.MethodPost, capacities, strings.Replace(createA, "512", fmt.Sprint(512+n), 1), key(i)))
			did("%s create %d %s", agent, a.status, a.code())
		case 2:
			a := send(s, requestOf(agent, http.MethodPut, teamA, strings.Replace(bigger, "1024", fmt.Sprint(1024+2*i+n), 1), key(i)))
			did("%s change %d %s", agent, a.status, a.code())
		case 3:
			a := send(s, requestOf(agent, http.MethodPost, teamA+"/release", "", key(i)))
			did("%s release %d %s", agent, a.status, a.code())
		case 4, 5, 6, 7:
			owner()
		case 8:
			w.follow()
			did("follow")
		case 9, 10:
			apply()
			did("apply")
		case 11, 12, 13:
			observe(s, true)
		case 14:
			observe(s, false)
		case 15:
			byHand()
		case 16:
			w.kube.fail(500)
			observe(s, false)
			w.kube.fail(0)
		case 17:
			if r.IntN(2) == 0 {
				forget(w)
				did("all lost")
			}
			taken, err := w.importing(t.Context(), true)
			if err != nil {
				t.Fatal(err)
			}
			did("import, left %q", taken.Left)
		}
		check(fmt.Sprint("step ", i))
	}
	for _, m := range w.gitlab.requests {
		if m.state == "opened" {
			w.state(m.number, "closed")
		}
	}
	did("close all")
	w.follow()
	if _, err := w.importing(t.Context(), true); err != nil {
		t.Error(err)
	}
	apply()
	observe(servers[0], false)
	observe(servers[1], false)
	check("at the end")
	o, _, onMain := parse()
	living := w.query("SELECT coalesce((SELECT concat(agent_id, ' ', phase) FROM capacity WHERE ended_at IS NULL), 'none')")
	if onMain && living != o+" ready" {
		t.Errorf("at the end %q, the file is of %s", living, o)
	} else if !onMain && living != "none" {
		t.Errorf("at the end %q lives, without a file or a resource", living)
	}
	if n := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NOT NULL AND phase NOT IN ('released', 'rejected')"); n != "0" {
		t.Errorf("%s ended with another phase", n)
	}
}
