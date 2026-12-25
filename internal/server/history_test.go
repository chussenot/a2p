package server

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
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
