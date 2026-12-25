package server

import (
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/store"
)

// Three agents want one name of two servers while everything happens that people and accidents do:
// merges by hand, files taken off main and put back, agents renamed and suspended, answers lost, the
// database lost or restored. After an import the file on main always has its owner, who can release it.
//
// A2P_SEEDS=1000-1200 looks for more: about 150 a minute.
func TestRecoveries(t *testing.T) {
	from, to := 1100, 1130
	if seeds := os.Getenv("A2P_SEEDS"); seeds != "" {
		if _, err := fmt.Sscanf(seeds, "%d-%d", &from, &to); err != nil {
			t.Fatal(err)
		}
	}
	// 1117 and 1164 found something once.
	for seed := from; seed < to; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			recoveries(t, uint64(seed))
		})
	}
}

func recoveries(t *testing.T, seed uint64) {
	const ops = "hilrnsmcfpo"
	w := newWorld(t)
	if _, err := store.ImportAgents(t.Context(), w.admin, []store.FormerAgent{{Name: "carol", Profile: profiles.URL + "/carol", TokenSHA256: sha256.Sum256([]byte("token-carol")), Policy: parsePolicy(t, unlimited)}}); err != nil {
		t.Fatal(err)
	}
	agents := []string{"alice", "bob", "carol"}
	ids, suspended := map[string]string{}, map[string]bool{}
	for _, a := range agents {
		w.policy(a, `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
		ids[a] = w.id(a)
	}
	second := w.start()
	r := rand.New(rand.NewPCG(seed, 2))
	// Half of them begin with a Capacity from before the registry, whose file has a name.
	former := ""
	if seed%2 == 0 {
		former = agents[r.IntN(3)]
		w.gitlab.merge(w.former(former, "create", "team-a", small, 1, 1))
		w.wantLeft(w.taken())
		w.named = map[string]string{former: ids[former]} // else an import stops once the name is another's
	}
	var freed []string // names that an agent had
	var done []string
	did := func(format string, args ...any) { done = append(done, fmt.Sprintf(format, args...)) }
	defer func() {
		if t.Failed() {
			t.Log(strings.Join(done, ", "))
		}
	}()
	who := func() string {
		for a, id := range ids {
			if strings.Contains(w.gitlab.files[teamAFile], id) {
				return a
			}
		}
		if w.gitlab.files[teamAFile] != "" {
			return former
		}
		return "-"
	}
	base, seen := map[string]string{}, 0
	note := func() {
		for ; seen < len(w.gitlab.made); seen++ {
			base[w.gitlab.made[seen]] = w.gitlab.files[teamAFile]
		}
	}
	mergeable := func(branch string) bool {
		c, ok := w.gitlab.branches[branch]
		return ok && w.gitlab.files[teamAFile] == map[bool]string{true: "", false: base[branch]}[c.action == "create"]
	}
	onlyImport := false // something was done by hand that only an import sees
	disputed := false   // the last import named the file, whose name does not agree with the last record
	imports := func(what string) {
		taken, err := w.importing(t.Context(), true)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			return
		}
		did("%s (left %d)", what, len(taken.Left))
		disputed = strings.Contains(strings.Join(taken.Left, "\n"), "no commit there that the server made names the same agent")
		if len(taken.Left) > 0 { // as while the living owner has an open request: the next one corrects it
			onlyImport = true
		}
		if len(w.gitlab.requests) == 0 { // the clock of the fake
			w.exec("UPDATE follower SET since = '2026-12-24T09:00:00Z'")
		}
	}
	wantOwner := func(when string, open bool) {
		t.Helper()
		if file, on := w.gitlab.files[teamAFile]; on {
			owner := w.query("SELECT coalesce((SELECT CASE WHEN " + map[bool]string{true: "EXISTS (SELECT FROM request WHERE capacity_uid = c.uid AND action = 'create' AND status = 'submitted')", false: "false"}[open] + " THEN '' ELSE agent_id END FROM capacity c WHERE ended_at IS NULL), 'nobody')")
			if file != "" && owner != "" && owner != ids[who()] {
				t.Errorf("%s: living owner %s, file of %s", when, owner, who())
			}
		}
	}
	removed, hasBackup := "", false
	var byHand []string     // the branches merged by hand
	orphan := func() bool { // one of them is of a request that was lost
		if onlyImport {
			return true
		}
		for _, b := range byHand {
			if w.query("SELECT count(*)::text FROM request WHERE branch = $1", b) == "0" {
				return true
			}
		}
		return false
	}
	for k := range 40 {
		agent, s := agents[r.IntN(3)], []*Server{w.server, second}[r.IntN(2)]
		switch op := r.IntN(12 + len(ops)); op {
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
			case 4:
				a = send(s, requestOf(agent, http.MethodPost, teamA+"/release", "", key(k)))
			default:
				a = send(s, requestOf(agent, http.MethodPost, capacities, createA, key(k)))
			}
			if op > 2 && a.status == 202 && w.gitlab.files[teamAFile] != "" && who() != agent {
				t.Errorf("%s was let at the file of %s", agent, who())
			}
			w.gitlab.set(nil, nil)
			note()
			did("%s %s: %d %s", agent, []string{"create", "create", "create", "change", "release"}[op], a.status, a.code())
		case 5, 6, 7, 8:
			if len(w.gitlab.requests) == 0 {
				continue
			}
			n := r.IntN(len(w.gitlab.requests)) + 1
			m := w.gitlab.requests[n-1]
			switch {
			case m.state == "opened" && op == 8:
				w.state(n, "closed")
				did("close %d", n)
			case m.state == "opened" && mergeable(m.branch):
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
			w.expire()
			s.deliverNext(t.Context())
			note()
			did("deliver")
		default:
			switch ops[op-12] {
			case 'o':
				w.observe()
				did("observe")
			case 'h':
				if f := w.gitlab.files[teamAFile]; f != "" {
					removed = f
					w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
					did("off by hand")
				}
			case 'p':
				if removed != "" && w.gitlab.files[teamAFile] == "" {
					w.gitlab.edit(func() { w.gitlab.files[teamAFile] = removed })
					onlyImport = true
					did("put back by hand")
				}
			case 'i':
				imports("import")
			case 'l':
				forget(w)
				imports("loss and import")
			case 'r':
				if !hasBackup {
					w.backup()
					hasBackup = true
					did("backup")
				} else {
					w.restore()
					w.backdate()
					for _, a := range agents { // their states are those of the backup
						suspended[a] = w.query("SELECT status FROM agent WHERE id = $1", ids[a]) == "suspended"
					}
					imports("restore and import")
				}
			case 'n':
				to := fmt.Sprintf("%s-%d", agent, k)
				if n := len(freed); n > 0 && r.IntN(2) == 0 { // a former name of another one, or its own
					if old := freed[r.IntN(n)]; w.query("SELECT count(*)::text FROM agent WHERE name = $1", old) == "0" {
						to = old
					}
				}
				freed = append(freed, w.query("SELECT name FROM agent WHERE id = $1", ids[agent]))
				if _, err := store.UpdateAgent(t.Context(), w.admin, ids[agent], store.AgentChanges{Name: &to}); err != nil {
					t.Fatal(err)
				}
				did("rename %s to %s", agent, to)
			case 's':
				status := store.Suspended
				if suspended[agent] {
					status = store.Active
				}
				w.status(ids[agent], status)
				suspended[agent] = !suspended[agent]
				did("%s %s", status, agent)
			case 'f': // a round in which GitLab fails for one or two lookups
				left := 1 + r.IntN(2)
				w.gitlab.set(func(q *http.Request) int {
					if left > 0 && q.Method == http.MethodGet && q.URL.Query().Get("source_branch") != "" && q.URL.Query().Get("state") == "all" {
						left--
						return 500
					}
					return 0
				}, nil)
				f := w.follower()
				err := f.round(t.Context())
				w.gitlab.set(nil, nil)
				did("follow with failures (%v)", err != nil)
			case 'c': // the branch of a closed merge request, merged by hand
				for _, m := range w.gitlab.requests {
					if m.state == "closed" && mergeable(m.branch) {
						w.gitlab.edit(func() { w.gitlab.push(m.branch); m.sha = sha(w.gitlab.head) })
						byHand = append(byHand, m.branch)
						onlyImport = true
						did("merge the closed %d by hand", m.number)
						break
					}
				}
			case 'm': // the branch of a queued request, merged by hand
				if len(w.gitlab.made) == 0 {
					continue
				}
				b := w.gitlab.made[r.IntN(len(w.gitlab.made))]
				has := false
				for _, m := range w.gitlab.requests {
					has = has || m.branch == b
				}
				if !has && mergeable(b) {
					w.gitlab.edit(func() { w.gitlab.push(b); delete(w.gitlab.branches, b) })
					byHand = append(byHand, b)
					did("merge %s by hand", b)
				}
			}
		}
	}
	for range 100 {
		w.expire()
		if !w.server.deliverNext(t.Context()) {
			break
		}
	}
	note()
	w.follow()
	did("deliver all, follow")
	if n := w.query("SELECT count(*)::text FROM request WHERE status = 'queued'"); n != "0" {
		t.Errorf("%s requests are queued", n)
	}
	if !orphan() {
		wantOwner("while open", true)
	}
	for _, m := range w.gitlab.requests {
		if m.state == "opened" {
			w.state(m.number, "closed")
		}
	}
	w.follow()
	did("close all")
	if !orphan() {
		wantOwner("at the end", false)
	}
	if t.Failed() {
		t.Log("place", w.place())
		for _, m := range w.gitlab.requests {
			t.Log(m.number, m.state, m.shown, "created", m.created, "updated", m.updated)
		}
		t.Log(w.query("SELECT coalesce(string_agg(concat_ws(' ', seq_or, type, data::text), E'\n'), '') FROM (SELECT id AS seq_or, type, data FROM event WHERE category <> 'administration' ORDER BY id) e"))
		t.Log(w.logs.String())
	}
	imports("last import")
	// A former file that somebody put back has only a name: it moves nothing.
	if file := w.gitlab.files[teamAFile]; former != "" && strings.Contains(file, `"`+former+`"`) &&
		(disputed || w.query("SELECT count(*)::text FROM capacity c JOIN agent a ON a.id = c.agent_id WHERE c.ended_at IS NULL AND a.name = $1", former) == "1") {
		return
	}
	wantOwner("after an import", false)
	if o := who(); o != "-" && !t.Failed() {
		if suspended[o] {
			w.status(ids[o], store.Active)
		}
		if a := w.release(o, 99); a.status != 202 {
			t.Errorf("%s cannot release: %s", o, a.raw)
		}
	}
}

// What people did with the merge requests of the server before the registry, by chance, before the
// upgrade. That server accepted a creation when there was no file and nothing open, and the rest from
// the owner in the file. A2P_UPGRADE_SEEDS=1-300 looks for more.
func TestUpgrades(t *testing.T) {
	from, to := 200, 230 // 207 and 222 found something once
	if seeds := os.Getenv("A2P_UPGRADE_SEEDS"); seeds != "" {
		if _, err := fmt.Sscanf(seeds, "%d-%d", &from, &to); err != nil {
			t.Fatal(err)
		}
	}
	for seed := from; seed < to; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			r := rand.New(rand.NewPCG(uint64(seed), 4))
			var done []string
			did := func(f string, a ...any) { done = append(done, fmt.Sprintf(f, a...)) }
			owner := func() string {
				for _, a := range []string{"alice", "bob", "old"} {
					if strings.Contains(w.gitlab.files[teamAFile], `"`+a+`"`) {
						return a
					}
				}
				return ""
			}
			base := map[int]string{}
			for k := range 25 {
				agent := []string{"alice", "bob", "old"}[r.IntN(3)]
				open := slices.ContainsFunc(w.gitlab.requests, func(m *fakeRequest) bool { return m.state == "opened" })
				switch op := r.IntN(10); {
				case op < 4 && !open:
					action := "create"
					if owner() != "" {
						agent, action = owner(), []string{"change", "release"}[r.IntN(2)]
					}
					n := w.former(agent, action, "team-a", small, k, k)
					base[n] = w.gitlab.files[teamAFile]
					did("%d: %s %s", n, agent, action)
				case op < 9 && len(w.gitlab.requests) > 0:
					n := r.IntN(len(w.gitlab.requests)) + 1
					m := w.gitlab.requests[n-1]
					switch {
					case m.state == "closed":
						w.state(n, "opened")
						did("open %d again", n)
					case m.state == "opened" && (op == 8 || base[n] != w.gitlab.files[teamAFile]):
						w.state(n, "closed")
						did("close %d", n)
					case m.state == "opened":
						w.gitlab.merge(n)
						did("merge %d", n)
					}
				case op == 9 && owner() != "":
					w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
					did("off by hand")
				}
			}
			for _, m := range w.gitlab.requests {
				if m.state == "opened" {
					w.state(m.number, "closed")
				}
			}
			taken := w.taken()
			if o := owner(); o != "" && w.owner() != o {
				t.Errorf("the file is of %s, the Capacity of %s: %s; left %q", o, w.owner(), strings.Join(done, ", "), taken.Left)
			}
		})
	}
}
