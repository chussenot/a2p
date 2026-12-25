package server

import (
	"crypto/sha256"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// GitLab had alice's creation, closed, and bob's, when hers was opened again and merged.
func overtaken(t *testing.T, bobs func(w *world)) *world {
	t.Helper()
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	bobs(w)
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	return w
}

func TestImportOfAnOvertakenCreation(t *testing.T) {
	t.Run("the newer one is closed later", func(t *testing.T) {
		w := overtaken(t, func(*world) {})
		forget(w)
		w.wantLeft(w.taken(), "namespace.team-a: its file on main is of alice, and the name belongs to bob")
		w.state(2, "closed")
		w.follow()
		w.want(w.release("alice", 5), 202, "")
	})
	t.Run("the newer one was taken off by hand", func(t *testing.T) {
		w := overtaken(t, func(w *world) {
			w.gitlab.merge(2)
			w.follow()
			w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
		})
		w.follow()
		w.wantPhase("ready observed")
		forget(w)
		w.wantLeft(w.taken(), "merge request 2: its create of namespace.team-a by bob was merged, and is recorded as past: the name belongs to alice")
		w.want(w.release("alice", 5), 202, "")
	})
}

// The time of a release that was merged by hand, without a merge request, is the database's.
func TestReleaseFoundLaterThanTheNextMerge(t *testing.T) {
	w := overtaken(t, func(w *world) {
		w.gitlab.merge(2)
		w.follow()
		w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
		w.want(w.release("bob", 3), 503, "outcome_unknown") // the server is killed here
		w.gitlab.set(nil, nil)
		branch := w.query("SELECT branch FROM request WHERE action = 'release'")
		w.gitlab.edit(func() { w.gitlab.push(branch) })
	})
	w.expire()
	w.deliver(1)
	w.follow()
	w.want(w.release("bob", 4), 200, "not_found")
	w.want(w.release("alice", 5), 202, "")
}

// alice was renamed carol, and every record of the database is lost.
func TestRenamedAndLost(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1)) // its record has no id
	w.taken()
	carol := "carol"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Name: &carol}); err != nil {
		t.Fatal(err)
	}
	w.want(w.send("alice", http.MethodPost, capacities, with("team-b", small), 2), 202, "")
	w.gitlab.merge(2)
	id := w.id("carol")
	storetest.Exec(t, w.database.URL, `SET session_replication_role = replica; DELETE FROM event; DELETE FROM request; DELETE FROM capacity;
		DELETE FROM credential_use; DELETE FROM credential; DELETE FROM policy; DELETE FROM agent`)
	if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), "--agent alice=ID") {
		t.Errorf("error = %v", err)
	}
	w.named = map[string]string{"alice": id}
	w.wantLeft(w.taken())
	if got := w.query("SELECT string_agg(c.name || ' ' || a.name || ' ' || a.id, ', ' ORDER BY c.name) FROM capacity c JOIN agent a ON a.id = c.agent_id"); got != "team-a carol "+id+", team-b carol "+id {
		t.Errorf("the owners are %s, want %s", got, id)
	}
}

// Another agent got the name before the import: a record with an id says that it is not the same.
func TestRecreatedBeforeTheImport(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.taken()
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	id := w.id("alice")
	storetest.Exec(t, w.database.URL, `SET session_replication_role = replica; DELETE FROM event; DELETE FROM request; DELETE FROM capacity;
		DELETE FROM credential_use; DELETE FROM credential; DELETE FROM policy; DELETE FROM agent`)
	if _, err := store.ImportAgents(t.Context(), w.admin, []store.FormerAgent{{Name: "alice", Profile: profiles.URL + "/alice", TokenSHA256: sha256.Sum256([]byte("token-alice")), Policy: parsePolicy(t, unlimited)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), id+" in the record of merge request 2") {
		t.Errorf("error = %v, want %s in it", err, id)
	}
	w.named = map[string]string{"alice": id}
	w.wantLeft(w.taken())
	if got := w.query("SELECT agent_id FROM capacity WHERE ended_at IS NULL"); got != id {
		t.Errorf("the owner is %s, want %s", got, id)
	}
}

// GitLab also lists the merge requests that only contain a commit.
func TestCommitInAnotherMergeRequest(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	branch := w.gitlab.requests[0].branch
	w.gitlab.edit(func() {
		w.gitlab.push(branch)
		w.gitlab.requests = []*fakeRequest{{number: 1, state: "opened", author: "owner", branch: "main", target: "stable", sha: sha(w.gitlab.head), created: time.Now()}}
	})
	forget(w)
	w.wantLeft(w.taken())
	if w.listed("alice") != "team-a" {
		t.Errorf("alice has %q", w.listed("alice"))
	}
}

// A fork can have a branch of any name.
func TestBranchOfAFork(t *testing.T) {
	w := waiting(t, "create")
	id, branch := w.query("SELECT id FROM request"), w.query("SELECT branch FROM request")
	w.gitlab.edit(func() {
		w.gitlab.branches["theirs"] = fakeCommit{branch: "theirs", message: "docs: x\n\nA2P-Request-Id: " + id + "\n", action: "create", path: teamAFile, content: "{}"}
		w.gitlab.requests = append(w.gitlab.requests, &fakeRequest{number: 1, state: "opened", author: "mallory", branch: "theirs"})
	})
	w.gitlab.merge(1)
	w.gitlab.edit(func() { w.gitlab.requests[0].branch, w.gitlab.requests[0].fork = branch, true })
	w.deliver(1)
	if got := w.query("SELECT status FROM request"); got == store.Merged {
		t.Error("a merge request of a fork counts as that of the request")
	}
}

// One merge request that GitLab cannot tell about does not keep the others.
func TestFailureOfOneMergeRequest(t *testing.T) {
	w := newWorld(t)
	w.want(w.send("bob", http.MethodPost, capacities, with("team-x", small), 1), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-y", small), 2), 202, "")
	branch, failing := w.gitlab.requests[0].branch, true
	w.state(1, "closed")
	w.gitlab.merge(2)
	w.gitlab.set(func(r *http.Request) int {
		if failing && r.URL.Query().Get("source_branch") == branch {
			return http.StatusInternalServerError
		}
		return 0
	}, nil)
	f := w.follower()
	for range 2 {
		if f.round(t.Context()) == nil {
			t.Error("the round had no error")
		}
	}
	statuses := func() []string {
		return strings.Fields(w.query("SELECT string_agg(status, ' ' ORDER BY merge_request) FROM request"))
	}
	if got := statuses(); !slices.Equal(got, []string{store.Submitted, store.Merged}) {
		t.Errorf("the requests are %v", got)
	}
	w.gitlab.edit(func() { failing = false })
	w.round(f)
	if got := statuses(); !slices.Equal(got, []string{store.Rejected, store.Merged}) {
		t.Errorf("the requests are %v once GitLab answers", got)
	}
}
