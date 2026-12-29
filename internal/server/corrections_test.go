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

// loseAll empties the database, the agents too.
func loseAll(w *world) {
	storetest.Exec(w.t, w.database.URL, `SET session_replication_role = replica; DELETE FROM event; DELETE FROM request; DELETE FROM capacity;
		DELETE FROM credential_use; DELETE FROM credential; DELETE FROM policy; DELETE FROM agent`)
}

// backdate makes the requests of a backup older than their merge requests: the clock of the fake
// GitLab is a day behind the database's.
func (w *world) backdate() {
	storetest.Exec(w.t, w.database.URL, `SET session_replication_role = replica;
		UPDATE request SET created_at = '2026-12-24T09:30:00Z'::timestamptz + (created_at - (SELECT min(created_at) FROM request))`)
}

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
		w.wantLeft(w.taken())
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
	w.want(w.release("bob", 4), 200, "already_released")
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
	loseAll(w)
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
	loseAll(w)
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

// The backup has bob's creation queued. Its branch was merged by hand, all the rest went through GitLab.
func TestImportOfCreationFoundOnMain(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
	w.want(w.create("bob", 1), 503, "outcome_unknown")
	w.backup()
	w.gitlab.set(nil, nil)
	w.gitlab.edit(func() { w.gitlab.push(w.gitlab.made[0]) })
	w.expire()
	w.deliver(1)
	w.want(w.release("bob", 2), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.want(w.create("alice", 3), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.restore()
	w.backdate()
	w.wantLeft(w.taken())
	if w.listed("alice") != "team-a" {
		t.Errorf("alice has %q, bob %q", w.listed("alice"), w.listed("bob"))
	}
	w.want(w.release("alice", 5), 202, "")
}

// The same with bob's release, and alice's change is still open.
func TestImportOfReleaseFoundOnMain(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("bob", 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
	w.want(w.release("bob", 2), 503, "outcome_unknown")
	w.backup()
	w.gitlab.set(nil, nil)
	w.gitlab.edit(func() {
		w.gitlab.push(w.gitlab.made[1])
		w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: 2, commit: w.gitlab.head, job: "success"})
	})
	w.expire()
	w.deliver(1)
	w.want(w.create("alice", 3), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.want(w.change("alice", 4), 202, "")
	w.restore()
	w.backdate()
	w.wantLeft(w.taken())
	if s := w.query("SELECT status FROM request WHERE action='change'"); s != "submitted" {
		t.Errorf("the open change is %s", s)
	}
	w.want(w.change("alice", 5), 200, "change_in_progress")
}

// alice's creation, rejected in the backup, was opened again and merged after bob's release.
func TestImportOfOwnCreationMergedLater(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
	w.want(w.create("bob", 2), 503, "outcome_unknown")
	w.backup()
	w.gitlab.set(nil, nil)
	w.gitlab.edit(func() { w.gitlab.push(w.gitlab.made[1]) })
	w.expire()
	w.deliver(1)
	w.want(w.release("bob", 3), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.restore()
	w.backdate()
	w.wantLeft(w.taken(), "merge request 2: its release of namespace.team-a by bob was merged, and is recorded as past: the name belongs to alice")
	w.want(w.release("alice", 5), 202, "")
}

// bob's merge request is closed, then its branch merged by hand. alice's file had been taken off by hand.
func TestClosedAndMergedByHand(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
	w.want(w.create("bob", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.gitlab.edit(func() { w.gitlab.push(w.gitlab.requests[1].branch) })
	w.wantLeft(w.taken())
	if w.listed("bob") != "team-a" || w.listed("alice") != "" {
		t.Errorf("the file is of bob, who has %q, and alice %q", w.listed("bob"), w.listed("alice"))
	}
}

// GitLab fails once, for the closing of bob's creation. alice's was opened again after it.
func TestFailureKeepsTheOrder(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.want(w.create("bob", 2), 202, "")
	w.follow()
	w.state(2, "closed")
	w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[1]) })
	w.state(1, "opened")
	w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[0]) })
	branch, failing := w.gitlab.requests[1].branch, true
	w.gitlab.set(func(r *http.Request) int {
		if failing && r.URL.Query().Get("source_branch") == branch {
			failing = false
			return 500
		}
		return 0
	}, nil)
	f := w.follower()
	_ = f.round(t.Context())
	for range 3 {
		w.round(f)
	}
	if s := w.query("SELECT string_agg(status, ' ' ORDER BY merge_request) FROM request"); s != "submitted rejected" {
		t.Errorf("the requests are %s", s)
	}
}

// However many merge requests are on the page.
func TestFollowerStopsWhenGitLabIsAway(t *testing.T) {
	w := newWorld(t)
	w.policy("bob", `{"max_open_changes":100,"kinds":{"namespace":{}}}`)
	const n = 12
	for i := range n {
		w.want(w.send("bob", http.MethodPost, capacities, with("team-"+string(rune('a'+i)), small), i+1), 202, "")
	}
	for i := 1; i <= n; i++ {
		w.state(i, "closed")
		w.gitlab.edit(func() { w.gitlab.touch(w.gitlab.requests[i-1]) })
	}
	calls := 0
	w.gitlab.set(func(r *http.Request) int {
		if r.URL.Query().Get("source_branch") != "" {
			calls++
			return 500
		}
		return 0
	}, nil)
	_ = w.follower().round(t.Context())
	if calls != 3 {
		t.Errorf("%d calls that failed in one round, want 3", calls)
	}
}

// Whoever may push puts a record of bob on alice's branch, whose merge request is closed. The owner
// of the platform merges that branch by hand.
func TestForgedCommitOfAClosedMergeRequest(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.gitlab.edit(func() {
		branch := w.gitlab.made[0]
		c := w.gitlab.branches[branch]
		c.message = strings.NewReplacer(w.id("alice"), w.id("bob"), "A2P-Agent: alice", "A2P-Agent: bob").Replace(c.message)
		w.gitlab.branches[branch] = c
		w.gitlab.requests[0].commits = []string{c.message}
		w.gitlab.push(branch)
		w.gitlab.requests[0].sha = sha(w.gitlab.head)
	})
	forget(w)
	if taken := w.taken(); !strings.Contains(strings.Join(taken.Left, "\n"), "namespace.team-a is on main") {
		t.Errorf("left %q", taken.Left)
	}
	if got := w.query("SELECT count(*)::text FROM capacity WHERE ended_at IS NULL"); got != "0" {
		t.Error("the file has an owner")
	}
}

// alice was renamed carol, another agent got the name, and the database is lost: nothing is left
// that says whose the record without an id is.
func TestNameThatTwoLostAgentsHad(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.taken()
	first, carol := w.id("alice"), "carol"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Name: &carol}); err != nil {
		t.Fatal(err)
	}
	w.want(w.send("alice", http.MethodPost, capacities, with("team-c", small), 2), 202, "")
	w.gitlab.merge(2)
	if _, err := store.ImportAgents(t.Context(), w.admin, []store.FormerAgent{{Name: "alice", Profile: profiles.URL + "/alice2", TokenSHA256: sha256.Sum256([]byte("token-alice2")), Policy: parsePolicy(t, unlimited)}}); err != nil {
		t.Fatal(err)
	}
	w.want(w.send("alice2", http.MethodPost, capacities, with("team-b", small), 3), 202, "")
	w.gitlab.merge(3)
	loseAll(w)
	if _, err := w.importing(t.Context(), true); err == nil || !strings.Contains(err.Error(), "--agent alice=") {
		t.Errorf("error = %v", err)
	}
	w.named = map[string]string{"alice": first}
	w.wantLeft(w.taken())
	if got := w.query("SELECT agent_id FROM capacity WHERE name = 'team-a'"); got != first {
		t.Errorf("team-a is of %s, and was of %s", got, first)
	}
}

// owner is the name of the agent whose namespace.team-a lives.
func (w *world) owner() string {
	return w.query("SELECT coalesce(string_agg(a.name, ' '), 'nobody') FROM capacity c JOIN agent a ON a.id = c.agent_id WHERE c.name = 'team-a' AND ended_at IS NULL")
}

// With the former server alice's creation was closed, bob's merged and its file taken off by hand, and alice's
// opened again and merged. The file names alice by her name.
func TestUpgradeWithAnOvertakenCreation(t *testing.T) {
	w := newWorld(t)
	w.state(w.former("alice", "create", "team-a", small, 1, 1), "closed")
	w.gitlab.merge(w.former("bob", "create", "team-a", small, 2, 2))
	w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.wantLeft(w.taken())
	if got := w.owner(); got != "alice" {
		t.Errorf("the file is of alice, the Capacity of %s", got)
	}
	if a := w.release("bob", 9); a.status == 202 {
		t.Errorf("bob may release the Capacity of alice: %s", a.raw)
	}
}

// Somebody edited alice's file so that nobody can read it. Once it is corrected it is hers, not bob's.
func TestImportOfAnUnreadableFile(t *testing.T) {
	w := overtaken(t, func(w *world) {
		w.gitlab.merge(2)
		w.follow()
		w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
	})
	content := w.gitlab.files[teamAFile]
	w.gitlab.edit(func() {
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], "{", `{"note":"by hand",`, 1)
	})
	forget(w)
	if left := w.taken().Left; !strings.Contains(strings.Join(left, "\n"), "namespace.team-a: its file on main cannot be read") {
		t.Errorf("left %q", left)
	}
	if a := w.release("bob", 8); a.status == 202 {
		t.Errorf("bob may release the Capacity of alice: %s", a.raw)
	}
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	w.wantLeft(w.taken())
	if got := w.owner(); got != "alice" {
		t.Errorf("the file is of alice, the Capacity of %s", got)
	}
	if a := w.release("bob", 9); a.status == 202 {
		t.Errorf("bob may release the Capacity of alice: %s", a.raw)
	}
}

// The commit of somebody else's merge request does not count, so it does not hide the server's either.
func TestForeignCommitAfterTheServers(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	message := w.gitlab.requests[0].commits[0]
	w.gitlab.merge(1)
	w.gitlab.edit(func() {
		w.gitlab.requests[0].description = "x" // altered
		forged := strings.NewReplacer(w.id("alice"), w.id("bob"), `"agent":"alice"`, `"agent":"bob"`).Replace(message)
		content := w.gitlab.files[teamAFile] // of alice still
		w.gitlab.branches["theirs"] = fakeCommit{branch: "theirs", message: forged, action: "update", path: teamAFile, content: content}
		w.gitlab.requests = append(w.gitlab.requests, &fakeRequest{number: 2, state: "opened", author: "mallory", branch: "theirs", commits: []string{forged}})
	})
	w.gitlab.merge(2)
	forget(w)
	_ = w.taken() // names the altered description
	if got := w.owner(); got != "alice" {
		t.Errorf("the file is of alice, the Capacity of %s", got)
	}
}

// A file from before the registry was released and put back by hand. Its name can be another agent's by now.
func TestFormerFilePutBack(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	content := w.gitlab.files[teamAFile]
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made names the same agent as the file: nobody gets it until the file has the id")
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = strings.Replace(content, `"alice"`, `"`+w.id("alice")+`"`, 1) })
	w.wantLeft(w.taken())
	w.want(w.release("alice", 4), 202, "")
}

// While the import asks GitLab about team-a, bob's file goes, and alice gets the name.
func TestImportWhileTheNameChangesHands(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("bob", 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.want(w.release("bob", 2), 202, "")
	content := w.gitlab.files[teamAFile]
	w.gitlab.merge(2)
	w.follow()
	// put back by hand, so that the import looks at its commits
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	done := false
	w.gitlab.set(nil, func(r *http.Request) int {
		if !done && r.URL.Query().Get("path") == teamAFile && strings.HasSuffix(r.URL.Path, "/commits") {
			done = true
			w.gitlab.edit(func() { delete(w.gitlab.files, teamAFile) })
			w.want(w.create("alice", 3), 202, "")
			w.gitlab.merge(3)
			w.follow()
		}
		return 0
	})
	if _, err := w.importing(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	w.gitlab.set(nil, nil)
	if got := w.owner(); got != "alice" {
		t.Errorf("the file is of alice, the Capacity of %s", got)
	}
}

// A branch that was merged by hand keeps the date of the server's commit. So alice's merge seems later
// than bob's, until an import reads whom the file names.
func TestCommitOlderThanItsMerge(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, cut), nil)
	w.want(w.create("bob", 2), 503, "outcome_unknown") // its commit is made now
	w.gitlab.set(nil, nil)
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.gitlab.edit(func() {
		delete(w.gitlab.files, teamAFile) // by hand
		w.gitlab.push(w.gitlab.made[1])   // by hand
	})
	w.expire()
	w.deliver(1)
	w.follow()
	w.want(w.release("alice", 3), 200, "not_found")
	w.wantLeft(w.taken())
	if got := w.owner(); got != "bob" {
		t.Errorf("after an import: the file is of bob, the Capacity of %s", got)
	}
}

// After the upgrade a closed branch of the former server is merged by hand: the file has a name, not an id.
func TestFormerBranchMergedByHand(t *testing.T) {
	w := newWorld(t)
	w.state(w.former("alice", "create", "team-a", small, 1, 1), "closed")
	w.wantLeft(w.taken())
	w.want(w.create("bob", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.gitlab.edit(func() {
		delete(w.gitlab.files, teamAFile)
		w.gitlab.push(w.gitlab.requests[0].branch)
	})
	w.wantLeft(w.taken())
	if got := w.owner(); got != "alice" {
		t.Errorf("the file is of alice, the Capacity of %s", got)
	}
	if a := w.release("bob", 9); a.status == 202 {
		t.Errorf("bob may release the Capacity of alice")
	}
}

// There is nothing to say and nothing to ask.
func TestRenamedAfterTheUpgrade(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	carol := "carol"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Name: &carol}); err != nil {
		t.Fatal(err)
	}
	if taken := w.taken(); len(taken.Left)+len(taken.Recorded) != 0 || w.owner() != "carol" {
		t.Errorf("%q, living %s", taken, w.owner())
	}
}

// Somebody put a commit and a file that name bob in the place of the server's, on alice's branch,
// and the owner of the platform merged it.
func TestReplacedCommitWithItsFile(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		as := strings.NewReplacer(w.id("alice"), w.id("bob"), "A2P-Agent: alice", "A2P-Agent: bob")
		b := w.gitlab.branches[m.branch]
		b.message, b.content = as.Replace(b.message), as.Replace(b.content)
		w.gitlab.branches[m.branch], m.commits = b, []string{b.message}
	})
	w.gitlab.merge(1)
	w.follow()
	w.wantLeft(w.taken(), "namespace.team-a: its file on main names "+w.id("bob")+", and the request that brought it is of alice: nobody can use it")
	w.want(w.release("bob", 2), 200, "not_found")
	w.want(w.release("alice", 3), 200, "not_found")
	forget(w)
	_ = w.taken() // names the description, which has another record
	if got := w.owner(); got != "bob" {
		t.Errorf("what was merged names bob twice, and the Capacity is of %s", got)
	}
}

func (w *world) rename(from, to string) {
	w.t.Helper()
	if _, err := store.UpdateAgent(w.t.Context(), w.admin, from, store.AgentChanges{Name: &to}); err != nil {
		w.t.Fatal(err)
	}
}

// newAlice is another agent, with the token of alice2, that has the name since it is free.
func (w *world) newAlice() {
	w.t.Helper()
	if _, err := store.ImportAgents(w.t.Context(), w.admin, []store.FormerAgent{{Name: "alice", Profile: profiles.URL + "/alice2", TokenSHA256: sha256.Sum256([]byte("token-alice2")), Policy: parsePolicy(w.t, unlimited)}}); err != nil {
		w.t.Fatal(err)
	}
}

// The file of the first alice, now carol, is put back after another agent, called alice since, had the name.
func TestFormerFileAndNewAlice(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	content := w.gitlab.files[teamAFile]
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.rename("alice", "carol")
	w.newAlice()
	w.want(w.create("alice2", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.want(w.release("alice2", 4), 202, "")
	w.gitlab.merge(4)
	w.follow()
	w.want(w.create("bob", 5), 202, "") // which ends the Capacity of the new alice
	w.state(5, "closed")
	w.follow()
	if got := w.owner(); got != "nobody" {
		t.Fatalf("team-a is of %s", got)
	}
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made names the same agent as the file")
	if got := w.owner(); got != "nobody" {
		t.Errorf("the file is of the first alice, now carol; and the Capacity of %s, by its name only", got)
	}
	if a := w.release("alice2", 9); a.status == 202 {
		t.Errorf("the new alice may release it")
	}
}

// carol was alice. Her last change is reverted: the file has her former name again.
func TestRevertedAfterARename(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	content := w.gitlab.files[teamAFile]
	w.rename("alice", "carol")
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = content })
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made names the same agent as the file")
	w.want(w.release("alice", 3), 202, "")
}

// Somebody wrote another name in a former file: the registry's owner keeps it, and the import names it.
func TestFormerFileWithAnotherName(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("bob", "create", "team-a", small, 1, 1))
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], `"bob"`, `"alice"`, 1) })
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made names the same agent as the file")
	w.want(w.release("alice", 2), 200, "not_found")
	w.want(w.release("bob", 3), 202, "")
}

// As TestReplacedCommitWithItsFile, but the merge request was closed and its branch merged by hand.
func TestReplacedCommitMergedByHand(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.state(1, "closed")
	w.follow()
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		as := strings.NewReplacer(w.id("alice"), w.id("bob"), "A2P-Agent: alice", "A2P-Agent: bob")
		b := w.gitlab.branches[m.branch]
		b.message, b.content = as.Replace(b.message), as.Replace(b.content)
		w.gitlab.branches[m.branch], m.commits = b, []string{b.message}
		w.gitlab.push(m.branch)
	})
	w.wantLeft(w.taken(), "namespace.team-a: its file on main names "+w.id("bob"))
	for _, agent := range []string{"alice", "bob"} {
		if a := w.release(agent, 4); a.status == 202 {
			t.Errorf("%s released it", agent)
		}
	}
}

// The branch of the first alice is merged by hand after the new alice had the name, which is all that the
// file has: nobody loses a Capacity by a name.
func TestFormerBranchAndNewAlice(t *testing.T) {
	w := newWorld(t)
	w.state(w.former("alice", "create", "team-a", small, 1, 1), "closed")
	w.wantLeft(w.taken())
	w.rename("alice", "carol")
	w.newAlice()
	w.want(w.create("alice2", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.gitlab.edit(func() {
		delete(w.gitlab.files, teamAFile)
		w.gitlab.push(w.gitlab.requests[0].branch)
	})
	w.wantLeft(w.taken())
	if got := w.owner(); got != "alice" {
		t.Errorf("the new alice lost it to %s, by a name", got)
	}
}

// --agent says whose another former record is.
func TestNamedForAnother(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.gitlab.merge(w.former("alice", "create", "team-b", small, 2, 2))
	description := w.gitlab.requests[1].description
	w.gitlab.edit(func() {
		w.gitlab.requests[1].description = "x"
		w.gitlab.requests[1].commits = nil
	})
	_ = w.taken()
	w.rename("alice", "carol")
	w.newAlice()
	w.gitlab.edit(func() {
		w.gitlab.requests[1].description = description
		w.gitlab.requests[1].commits = []string{w.gitlab.history[1].message}
	})
	w.named = map[string]string{"alice": w.id("alice")}
	w.wantLeft(w.taken())
	w.want(w.release("alice", 5), 202, "")
}

// Somebody writes in the file of bob the name of alice, who had the Capacity before the registry.
func TestNameWrittenOverAnID(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.want(w.create("bob", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.gitlab.edit(func() {
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], w.id("bob"), "alice", 1)
	})
	w.wantLeft(w.taken(), "namespace.team-a is on main, and no commit there that the server made names the same agent as the file")
	if got := w.owner(); got != "bob" {
		t.Errorf("the last commit of the server is of bob, the Capacity of %s", got)
	}
	if a := w.release("alice", 4); a.status == 202 {
		t.Errorf("alice may release the Capacity of bob")
	}
}

// The same with the owner's own name, which another agent had before the registry.
func TestOwnNameWrittenOverAnID(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.wantLeft(w.taken())
	w.want(w.release("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.rename("alice", "carol")
	w.newAlice()
	w.want(w.create("alice2", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.gitlab.edit(func() {
		w.gitlab.files[teamAFile] = strings.Replace(w.gitlab.files[teamAFile], w.id("alice"), "alice", 1)
	})
	w.wantLeft(w.taken())
	if got := w.owner(); got != "alice" {
		t.Errorf("the Capacity of the new alice is of %s", got)
	}
}

// The former commit on main has no record, and a later request of its owner is closed.
func TestSquashedFormerCommit(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.gitlab.edit(func() { w.gitlab.history[0].message = "Merge of a request, squashed" })
	w.wantLeft(w.taken())
	w.want(w.change("alice", 2), 202, "")
	w.state(2, "closed")
	w.follow()
	w.wantLeft(w.taken())
	w.want(w.release("alice", 3), 202, "")
}

// A change of the first Capacity of alice was opened again and merged on her second one.
func TestFormerChangeOnTheNextCapacity(t *testing.T) {
	w := newWorld(t)
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 1, 1))
	w.state(w.former("alice", "change", "team-a", `{"cpu_millicores":600,"memory_mib":512,"pods":5}`, 2, 2), "closed")
	w.gitlab.merge(w.former("alice", "release", "team-a", "", 3, 3))
	w.gitlab.merge(w.former("alice", "create", "team-a", small, 4, 4))
	w.state(2, "opened")
	w.gitlab.merge(2)
	w.wantLeft(w.taken())
	const uid = "SELECT uid FROM capacity WHERE ended_at IS NULL"
	before := w.query(uid)
	w.want(w.change("alice", 5), 202, "")
	w.follow()
	if taken := w.taken(); len(taken.Left)+len(taken.Recorded) != 0 {
		t.Errorf("while open: recorded %q left %q", taken.Recorded, taken.Left)
	}
	w.state(5, "closed")
	w.follow()
	if taken := w.taken(); len(taken.Left)+len(taken.Recorded) != 0 || w.query(uid) != before {
		t.Errorf("closed: recorded %q left %q, living %s, was %s", taken.Recorded, taken.Left, w.query(uid), before)
	}
}

// As TestReplacedCommitMergedByHand, after bob had the name and released it.
func TestReplacedCommitAfterARelease(t *testing.T) {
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
	w.gitlab.edit(func() {
		m := w.gitlab.requests[0]
		as := strings.NewReplacer(w.id("alice"), w.id("bob"), "A2P-Agent: alice", "A2P-Agent: bob")
		b := w.gitlab.branches[m.branch]
		b.message, b.content = as.Replace(b.message), as.Replace(b.content)
		w.gitlab.branches[m.branch], m.commits = b, []string{b.message}
		w.gitlab.push(m.branch)
	})
	w.wantLeft(w.taken(), "namespace.team-a: its file on main names "+w.id("bob"))
	if a := w.release("bob", 4); a.status == 202 {
		t.Errorf("the import said that nobody can use it, and bob released it")
	}
}

// Nothing by hand on main. The new alice's change is opened again and closed after her release was
// merged; then the closed creation of the first alice, now carol, is opened again and merged. The
// requests are lost.
func TestLossWithAReusedName(t *testing.T) {
	w := newWorld(t)
	w.state(w.former("alice", "create", "team-a", small, 1, 1), "closed")
	w.wantLeft(w.taken())
	w.rename("alice", "carol")
	w.newAlice()
	w.want(w.create("alice2", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.want(w.change("alice2", 3), 202, "")
	w.state(3, "closed")
	w.follow()
	w.want(w.release("alice2", 4), 202, "")
	w.gitlab.merge(4)
	w.gitlab.edit(func() { // the fake closes a minute after the creation: the release was merged before that
		m := w.gitlab.requests[3]
		m.created = w.gitlab.requests[2].created.Add(10 * time.Second)
		m.merged = m.created.Add(10 * time.Second)
	})
	w.follow()
	w.state(1, "opened")
	w.gitlab.merge(1)
	w.follow()
	if got := w.owner(); got != "carol" {
		t.Fatalf("before the loss: %s", got)
	}
	forget(w)
	w.named = map[string]string{"alice": w.id("carol")}
	_ = w.taken()
	if got := w.owner(); got != "carol" {
		t.Errorf("the file is of carol, the Capacity of %s", got)
	}
	if a := w.release("alice2", 9); a.status == 202 {
		t.Errorf("the new alice may release it")
	}
}
