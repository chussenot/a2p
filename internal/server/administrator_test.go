package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/store"
)

func (w *world) administratorReleases() string {
	w.t.Helper()
	request, err := store.ReleaseCapacity(w.t.Context(), w.admin, "namespace.team-a")
	if err != nil {
		w.t.Fatal(err)
	}
	return request
}

// The agent is revoked, and its Capacity is released all the same, by the way that every request goes.
func TestAdministratorReleases(t *testing.T) {
	for name, revoked := range map[string]bool{"active": false, "revoked": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.ready()
			w.follow()
			w.observe()
			w.backup()
			if revoked {
				w.status("alice", store.Revoked)
			}
			writes := w.writes()
			request := w.administratorReleases()
			if w.writes() != writes {
				t.Error("the command wrote to GitLab")
			}
			if _, err := store.ReleaseCapacity(t.Context(), w.admin, "namespace.team-a"); err == nil || !strings.Contains(err.Error(), request) {
				t.Errorf("twice: %v", err)
			}
			if !revoked {
				w.want(w.release("alice", 2), 200, "change_in_progress")
			}
			w.gitlab.set(nil, on(http.MethodPost, commitCall, cut)) // done, and nobody knows
			w.deliver(1)
			w.gitlab.set(nil, nil)
			w.deliver(1)
			branch := "a2p/namespace/team-a/" + request
			if len(w.gitlab.requests) != 2 || w.gitlab.requests[1].branch != branch {
				t.Fatalf("%d merge requests", len(w.gitlab.requests))
			}
			c, admin := w.gitlab.branches[branch], w.database.AdminName
			if c.author != admin || c.email != admin+"@administrator.a2p.invalid" || !strings.Contains(c.message, "\nA2P-Administrator: "+admin+"\n") ||
				!strings.Contains(c.message, "\nA2P-Agent-Id: "+w.id("alice")+"\n") || strings.Contains(c.message, "Fingerprint") {
				t.Errorf("the commit is %+v", c)
			}
			if text := w.gitlab.requests[1].description; !strings.Contains(text, "Administrator `"+admin+"` asks to release") || !strings.Contains(text, "Merging destroys") {
				t.Errorf("the merge request says %s", text)
			}
			w.gitlab.merge(2)

			check := func(when string) {
				t.Helper()
				if got := w.query("SELECT string_agg(concat_ws(' ', action, status, actor_type, actor_id = CASE action WHEN 'release' THEN $1 ELSE agent_id END, decided_by, project_id, key_digest IS NULL, fingerprint IS NULL), ', ' ORDER BY action) FROM request", admin); got != "create succeeded agent t owner 7 f f, release "+when+" administrator t owner 7 t t" {
					t.Errorf("%s: the requests are %s", when, got)
				}
			}
			w.follow()
			w.kube.remove()
			w.observe()
			check("succeeded")
			if got := w.query("SELECT concat_ws(' ', phase, ended_at IS NOT NULL) FROM capacity"); got != "released t" {
				t.Errorf("the Capacity is %s", got)
			}
			if !revoked {
				requests, events := w.past("alice", "")
				if len(requests) != 2 || requests[0]["requested_by"] != "administrator" || requests[1]["requested_by"] != "agent" || requests[0]["policy_version"] != nil {
					t.Errorf("the history is %v", requests)
				}
				for _, e := range events {
					if e["request"] == request && e["type"] == "request.accepted" && e["source"] != "a2p" {
						t.Errorf("event %v", e)
					}
				}
			}

			// A backup from before it: GitLab's record says the same, and somebody else runs the import.
			w.restore()
			w.gitlab.edit(func() {
				m := w.gitlab.requests[1]
				as := func(s string) string { return strings.ReplaceAll(s, admin, "former_admin") }
				m.description, m.commits = as(m.description), []string{as(m.commits[0])}
				for i := range w.gitlab.history {
					w.gitlab.history[i].message = as(w.gitlab.history[i].message)
				}
			})
			admin = "former_admin"
			w.wantLeft(w.taken())
			check("merged")
		})
	}
}

func TestAdministratorReleasesWhatIsNotOnMain(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
	request := w.administratorReleases()
	w.deliver(1)
	if got := w.query("SELECT status || ' ' || reason FROM request WHERE id = $1", request); got != "not_submitted main_changed" {
		t.Errorf("the request is %s", got)
	}
	w.administratorReleases() // nothing is in its way
}

// Whoever has the server's password keeps the Capacity locked.
func TestAdministratorReleasesWhatTheServerHolds(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.follow()
	for _, lock := range []string{"SELECT FROM capacity FOR UPDATE", "SELECT FROM request FOR UPDATE", "UPDATE capacity SET observation_number = observation_number"} {
		tx, err := w.server.database.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(t.Context(), lock); err != nil {
			t.Fatal(err)
		}
		request := w.administratorReleases()
		_ = tx.Rollback(t.Context())
		w.exec("UPDATE request SET status = 'not_submitted' WHERE id = $1", request)
	}
}
