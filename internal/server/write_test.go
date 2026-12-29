package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/ucp"
)

func with(name, parameters string) string {
	return fmt.Sprintf(`{"kind":"namespace","name":%q,"parameters":%s}`, name, parameters)
}

func (w *world) send(agent, method, path, body string, k int) reply {
	return send(w.server, requestOf(agent, method, path, body, key(k)))
}

// What GitLab and the owner get.
func TestWhatIsWritten(t *testing.T) {
	w := newWorld(t)
	w.ready()
	c := w.gitlab.files["terraform/platform/capacity/team-a.json"]
	if owner, p, err := withModule("namespace").Parse("team-a", []byte(c)); err != nil || owner != w.id("alice") || p["pods"] != 5 {
		t.Errorf("file: %s", c)
	}
	w.want(w.change("alice", 2), 202, "")
	id := w.query("SELECT id FROM request WHERE action = 'change'")
	commit := w.gitlab.branches["a2p/namespace/team-a/"+id]
	if commit.author != "alice" || commit.email != w.id("alice")+"@a2p.invalid" || commit.action != "update" || !strings.HasPrefix(commit.message, "chore(capacity): change namespace team-a\n") ||
		!strings.Contains(commit.message, "\nA2P-Agent: alice\nA2P-Agent-Id: "+w.id("alice")+"\nA2P-Request-Id: "+id+"\n") || !strings.Contains(commit.content, `"cpu_millicores": 1000`) {
		t.Errorf("commit: %+v", commit)
	}
	record, ok := capacity.ParseDescription(w.gitlab.requests[1].description)
	if fromCommit, _ := capacity.ParseCommitMessage(commit.message); !ok || record.Request != fromCommit.Request || record.Action != "change" || record.RequestID != id || record.AgentID != w.id("alice") {
		t.Errorf("record: %+v", record)
	}
	w.gitlab.merge(2)
	w.want(w.release("alice", 3), 202, "")
	if commit := w.gitlab.branches[w.gitlab.made[2]]; commit.action != "delete" || commit.content != "" {
		t.Errorf("commit: %+v", commit)
	}
	if got := strings.Join(w.gitlab.writes, " "); got != strings.TrimSpace(strings.Repeat("/repository/commits /merge_requests ", 3)) {
		t.Errorf("writes: %s", got)
	}
}

func TestRefusedInput(t *testing.T) {
	w := newWorld(t)
	for _, tt := range []struct {
		name, body string
		status     int
		code, path string
	}{
		{"not JSON", `{"kind":`, 400, "invalid_request", ""},
		{"twice", createA + createA, 400, "invalid_request", ""},
		{"a member twice", `{"kind":"namespace","kind":"namespace","name":"a","parameters":{}}`, 400, "invalid_request", ""},
		{"a list", `[]`, 400, "invalid_request", ""},
		{"null", `null`, 400, "invalid_request", ""},
		{"unknown field", strings.Replace(createA, `{"kind"`, `{"owner":"bob","kind"`, 1), 200, "invalid_parameters", "$.owner"},
		{"strange field", strings.Replace(createA, `{"kind"`, `{"a.b":1,"kind"`, 1), 200, "invalid_parameters", `$["a.b"]`},
		{"other case", strings.Replace(createA, `"kind"`, `"Kind"`, 1), 200, "invalid_parameters", "$.Kind"},
		{"no name", `{"kind":"namespace","parameters":{}}`, 200, "invalid_parameters", "$.name"},
		{"kind is a number", strings.Replace(createA, `"namespace"`, `1`, 1), 200, "invalid_parameters", "$.kind"},
		{"name is null", strings.Replace(createA, `"team-a"`, `null`, 1), 200, "invalid_parameters", "$.name"},
		{"parameters are a list", with("a", `[]`), 200, "invalid_parameters", "$.parameters"},
		{"parameters are null", with("a", `null`), 200, "invalid_parameters", "$.parameters"},
		{"unknown kind", strings.Replace(createA, "namespace", "mainframe", 1), 403, "forbidden", ""},
		{"path in the name", with("../../x", small), 200, "invalid_parameters", "$.name"},
		{"quick action in the name", with("a\n/merge", small), 200, "invalid_parameters", "$.name"},
		{"cpu", with("a", `{"cpu":500,"memory_mib":512,"pods":5,"cpu_millicores":500}`), 200, "invalid_parameters", "$.parameters.cpu"},
		{"out of range", with("a", `{"cpu_millicores":500,"memory_mib":64,"pods":5}`), 200, "invalid_parameters", "$.parameters.memory_mib"},
		{"not whole", with("a", `{"cpu_millicores":500,"memory_mib":512.5,"pods":5}`), 200, "invalid_parameters", "$.parameters.memory_mib"},
		{"above the limit", with("a", `{"cpu_millicores":2000,"memory_mib":512,"pods":5}`), 200, "limit_exceeded", "$.parameters.cpu_millicores"},
		{"too large", with("a", `"`+strings.Repeat("a", bodyLimit)+`"`), 413, "body_too_large", ""},
	} {
		a := w.send("alice", http.MethodPost, capacities, tt.body, 1)
		if a.status != tt.status || a.code() != tt.code {
			t.Errorf("%s: %d %s", tt.name, a.status, a.raw)
			continue
		}
		if tt.status == 200 && (a.message()["path"] != tt.path || a.message()["severity"] != "recoverable") {
			t.Errorf("%s: %v", tt.name, a.message())
		}
		if tt.code == "limit_exceeded" && !strings.Contains(a.message()["content"].(string), "1000") {
			t.Errorf("the limit is not stated: %v", a.message())
		}
	}
	for _, k := range []string{"", "short", strings.Repeat("a", 21), strings.Repeat("a", 256), strings.Repeat("é", 30), strings.Repeat("a", 30) + "\t"} {
		r := requestOf("alice", http.MethodPost, capacities, createA, "")
		r.Header["Idempotency-Key"] = []string{k}
		w.want(send(w.server, r), 400, "invalid_request")
	}
	r := requestOf("alice", http.MethodPost, capacities, createA, key(1))
	r.Header.Set("Content-Type", "text/plain")
	w.want(send(w.server, r), 415, "unsupported_media_type")
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Body = http.NoBody
	w.want(send(w.server, r), 400, "invalid_request")
	w.wantWrites(0)

	w.policy("alice", otherKind)
	w.want(w.create("alice", 1), 403, "forbidden")
	w.wantWrites(0)
}

func TestReleaseBody(t *testing.T) {
	w := newWorld(t)
	w.ready()
	path := teamA + "/release"
	w.want(w.send("alice", http.MethodPost, path, `{"force":true}`, 2), 200, "invalid_parameters")
	w.want(w.send("alice", http.MethodPost, path, `[]`, 2), 400, "invalid_request")
	w.wantWrites(2)
	w.want(w.send("alice", http.MethodPost, path, `{}`, 2), 202, "")
}

func TestExistingCapacity(t *testing.T) {
	w := newWorld(t)
	both := func(agent string, status int, code string) {
		t.Helper()
		w.want(w.change(agent, 10), status, code)
		w.want(w.release(agent, 11), status, code)
	}
	both("alice", 200, "not_found")
	w.want(w.create("alice", 1), 202, "")
	both("alice", 200, "change_in_progress")
	both("bob", 200, "not_found")
	w.gitlab.edit(func() { w.gitlab.requests[0].state = "closed" })
	both("alice", 200, "not_found")

	w = newWorld(t)
	w.ready()
	both("bob", 200, "not_found")
	w.follow()
	w.want(w.send("bob", http.MethodPut, teamA, `{"parameters":`+small+`}`, 2), 200, "not_found") // also when he guesses them
	w.want(w.send("alice", http.MethodPut, teamA, `{"parameters":`+small+`}`, 2), 200, "no_change")
	w.want(w.send("alice", http.MethodPut, teamA, `{"parameters":{"pods":6}}`, 2), 200, "invalid_parameters")
	w.want(w.send("alice", http.MethodPut, teamA, `{"parameters":{"cpu_millicores":2000,"memory_mib":512,"pods":5}}`, 2), 200, "limit_exceeded")
	w.want(w.send("alice", http.MethodPut, capacities+"/other.x", `{"parameters":{}}`, 2), 403, "forbidden")
	w.want(w.send("alice", http.MethodPut, capacities+"/namespace.X", `{"parameters":{}}`, 2), 200, "not_found")
	w.wantWrites(2)
	w.want(w.change("alice", 2), 202, "")
	a := w.release("alice", 3)
	w.want(a, 200, "change_in_progress")
	if !strings.Contains(a.message()["content"].(string), "/merge_requests/2") {
		t.Errorf("the open merge request is not named: %v", a.message())
	}
	w.gitlab.edit(func() { w.gitlab.requests[1].state = "closed" })

	// The policy was reduced: a change is refused, a release is not.
	w.policy("alice", otherKind)
	w.want(w.change("alice", 4), 403, "forbidden")
	w.want(w.release("alice", 5), 202, "")
	w.policy("alice", limited)
	w.gitlab.merge(3)
	both("alice", 200, "already_released")
	// The owner of main can also remove a file by hand.
	w = newWorld(t)
	w.ready()
	w.gitlab.edit(func() { clear(w.gitlab.files) })
	both("alice", 200, "already_released")
}

func TestName(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.want(w.create("alice", 2), 200, "change_in_progress")
	w.want(w.create("bob", 3), 200, "name_unavailable")
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.want(w.create("alice", 2), 200, "name_unavailable")
	w.want(w.create("bob", 3), 200, "name_unavailable")
	w.want(w.release("alice", 4), 202, "")
	w.gitlab.edit(func() { w.gitlab.apply = "pending" })
	w.gitlab.merge(2)
	w.want(w.create("bob", 3), 200, "name_unavailable") // the resources are there
	w.kube.remove()
	w.want(w.create("bob", 3), 200, "name_unavailable") // the removal is not executed
	w.gitlab.edit(func() { w.gitlab.pipelines[1].job = "success" })
	w.kube.fail(500)
	w.want(w.create("bob", 3), 503, "upstream_unavailable")
	w.kube.fail(401) // to repeat the request would not help
	w.want(w.create("bob", 3), 502, "upstream_refused")
	w.wantWrites(4)
	w.kube.fail(0)
	w.want(w.create("bob", 3), 202, "")

	// A file a2p does not understand has the name too, and so has a resource made by hand.
	w = newWorld(t)
	w.gitlab.files["terraform/platform/capacity/team-a.json"] = `broken`
	w.want(w.create("alice", 1), 200, "name_unavailable")
	w.want(w.change("alice", 1), 200, "not_found")
	w = newWorld(t)
	w.kube.edit(func() { w.kube.objects[namespacePath] = `{}` })
	w.want(w.create("alice", 1), 200, "name_unavailable")
	w.wantWrites(0)
}

func TestReplay(t *testing.T) {
	w := newWorld(t)
	first := w.create("alice", 1)
	w.want(first, 202, "")
	same := func() {
		t.Helper()
		if a := w.create("alice", 1); a.status != 202 || a.raw != first.raw || a.header.Get("Location") != teamA {
			t.Errorf("replay: %d %s, first %s", a.status, a.raw, first.raw)
		}
		w.wantWrites(2)
	}
	same()
	w.server = w.start() // no state of its own
	same()
	w.gitlab.edit(func() { w.gitlab.requests[0].state = "closed" })
	same()
	w.gitlab.merge(1)
	same()
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	same()
	w.policy("alice", otherKind) // an accepted request stays accepted
	same()
	for name, a := range map[string]reply{
		"other operation": w.release("alice", 1),
		"other Capacity":  w.send("alice", http.MethodPost, capacities, with("team-b", small), 1),
		"other body":      w.send("alice", http.MethodPost, capacities, createA+" ", 1),
	} {
		if a.status != 409 || a.code() != "idempotency_key_reused" {
			t.Errorf("%s: %d %s", name, a.status, a.raw)
		}
	}
	w.wantWrites(2)
	// The key of another agent is another key.
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 1), 202, "")
	// A refusal does not use up a key.
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 2), 200, "change_in_progress")
	w.want(w.send("bob", http.MethodPost, capacities, with("team-c", small), 2), 202, "")
	w.gitlab.edit(func() { w.gitlab.requests = nil }) // GitLab was built again
	if a := w.create("alice", 1); a.raw != first.raw {
		t.Errorf("without the merge request: %d %s", a.status, a.raw)
	}
}

// Somebody who can open merge requests cannot speak for the server.
func TestForeignMergeRequest(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	before := w.get("alice", teamA).capacity()
	w.gitlab.edit(func() {
		for _, branch := range []string{w.gitlab.made[0], "a2p/namespace/team-a/2"} {
			imitation := *w.gitlab.requests[0]
			imitation.number, imitation.author, imitation.branch, imitation.state = len(w.gitlab.requests)+1, "mallory", branch, "merged"
			w.gitlab.requests = append(w.gitlab.requests, &imitation)
		}
	})
	after := w.get("alice", teamA).capacity()
	if after["phase"] != "requested" || !reflect.DeepEqual(after["change"], before["change"]) {
		t.Errorf("before %v, after %v", before, after)
	}
	w.want(w.change("alice", 2), 200, "change_in_progress")
	w.want(w.get("mallory", teamA), 401, "unauthorized")
}

// The server puts its name on a branch only when it has exactly the commit of the request.
func TestForeignBranch(t *testing.T) {
	check := func(t *testing.T, w *world, again func() reply, writes int) {
		w.want(again(), 502, "upstream_refused")
		w.wantWrites(writes) // the last is the commit that GitLab refuses
		if got := w.query("SELECT status || ' ' || reason FROM request ORDER BY created_at DESC LIMIT 1"); got != "not_submitted branch_altered" {
			t.Errorf("the request is %s", got)
		}
		if lines := w.logs.lines(t, "a request was not submitted"); len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["branch"] != w.gitlab.made[len(w.gitlab.made)-1] {
			t.Errorf("log: %v", lines)
		}
	}
	for name, edit := range map[string]func(*world, *fakeCommit){
		"no record":            func(_ *world, c *fakeCommit) { c.message = "hello" },
		"another request":      func(_ *world, c *fakeCommit) { c.message = strings.ReplaceAll(c.message, "req-", "req-0") },
		"another file":         func(_ *world, c *fakeCommit) { c.path = ".gitlab-ci.yml" },
		"another file too":     func(_ *world, c *fakeCommit) { c.moreFiles = []any{map[string]any{"new_path": ".gitlab-ci.yml"}} },
		"a commit more":        func(_ *world, c *fakeCommit) { c.moreCommits = []any{map[string]any{"message": "hello"}} },
		"another action":       func(_ *world, c *fakeCommit) { c.action = "update" },
		"a removal":            func(_ *world, c *fakeCommit) { c.action = "delete" },
		"other parameters":     func(_ *world, c *fakeCommit) { c.content = strings.Replace(c.content, "500", "4000", 1) },
		"another owner in it":  func(w *world, c *fakeCommit) { c.content = strings.Replace(c.content, w.id("alice"), w.id("bob"), 1) },
		"nothing that is ours": func(_ *world, c *fakeCommit) { *c = fakeCommit{} },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.gitlab.set(on(http.MethodPost, "/merge_requests", cut), nil)
			w.want(w.create("alice", 1), 503, "outcome_unknown")
			w.gitlab.set(nil, nil)
			c := w.gitlab.branches[w.gitlab.made[0]]
			edit(w, &c)
			w.gitlab.branches[w.gitlab.made[0]] = c
			check(t, w, func() reply { return w.create("alice", 1) }, 2)
			if len(w.gitlab.requests) != 0 {
				t.Error("a merge request was made")
			}
			w.want(w.create("alice", 1), 202, "") // the key and the name are free again
		})
	}
	t.Run("a release that was cut off", func(t *testing.T) {
		for _, altered := range []bool{false, true} {
			w := newWorld(t)
			w.ready()
			w.gitlab.set(on(http.MethodPost, "/merge_requests", cut), nil)
			w.want(w.release("alice", 2), 503, "outcome_unknown")
			w.gitlab.set(nil, nil)
			if !altered {
				w.want(w.release("alice", 2), 202, "")
				w.wantWrites(5)
				continue
			}
			c := w.gitlab.branches[w.gitlab.made[1]]
			c.path = "terraform/platform/capacity/team-b.json"
			w.gitlab.branches[w.gitlab.made[1]] = c
			check(t, w, func() reply { return w.release("alice", 2) }, 4)
		}
	})
}

// The owner can reopen an old merge request, which then says where the Capacity is.
func TestReopened(t *testing.T) {
	state := func(w *world, number int, state string) {
		w.gitlab.edit(func() { w.gitlab.requests[number-1].state = state })
		w.follow()
	}
	t.Run("a creation", func(t *testing.T) {
		w := newWorld(t)
		w.want(w.create("alice", 1), 202, "")
		state(w, 1, "closed")
		w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(createA, "500", "700", 1), 2), 202, "")
		state(w, 2, "closed")
		w.wantPhase("rejected closed_without_merge") // hers, not his
		if a, b := w.listed("alice"), w.listed("bob"); a != "" || b != "" {
			t.Errorf("closed, and listed: %q, %q", a, b)
		}
		state(w, 1, "opened")
		if a, b := w.listed("alice"), w.listed("bob"); a != "team-a" || b != "" {
			t.Errorf("opened again, and listed: %q, %q", a, b)
		}
		w.wantPhase("requested awaiting_merge")
		if c := w.get("alice", teamA).capacity(); c["parameters"].(map[string]any)["cpu_millicores"] != 500.0 || c["change"].(map[string]any)["number"] != 1.0 {
			t.Errorf("another agent's request is shown: %v", c)
		}
		w.want(w.create("bob", 3), 200, "name_unavailable")
		w.want(w.create("alice", 4), 200, "change_in_progress")
		if a := w.get("bob", teamA); a.phase() != "rejected closed_without_merge" || a.capacity()["change"].(map[string]any)["number"] != 2.0 {
			t.Errorf("bob sees another agent's Capacity: %s", a.raw)
		}
		w.gitlab.merge(1)
		w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
		w.wantPhase("ready observed")
		state(w, 2, "opened") // which can no longer be merged, and is not Alice's concern
		if a := w.get("alice", teamA); a.capacity()["change"].(map[string]any)["number"] != 1.0 {
			t.Errorf("another agent's merge request is shown: %s", a.raw)
		}
		w.want(w.change("alice", 5), 202, "")
	})
	t.Run("a change", func(t *testing.T) {
		w := newWorld(t)
		w.ready()
		w.want(w.change("alice", 2), 202, "")
		state(w, 2, "closed")
		w.want(w.release("alice", 3), 202, "")
		state(w, 3, "closed")
		state(w, 2, "opened")
		w.want(w.release("alice", 4), 200, "change_in_progress")
		if a := w.get("alice", teamA); a.capacity()["change"].(map[string]any)["number"] != 2.0 {
			t.Errorf("the open change is not shown: %s", a.raw)
		}
	})
}

func TestInterruptedWrites(t *testing.T) {
	commits, requests := "/repository/commits", "/merge_requests"
	for name, fail := range map[string]struct{ before, after func(*http.Request) int }{
		"cut before the commit":         {before: on(http.MethodPost, commits, cut)},
		"cut after the commit":          {after: on(http.MethodPost, commits, cut)},
		"500 after the commit":          {after: on(http.MethodPost, commits, 500)},
		"commit refused":                {before: on(http.MethodPost, commits, 403)},
		"no such project":               {before: on(http.MethodPost, commits, 404)},
		"cut before the merge request":  {before: on(http.MethodPost, requests, cut)},
		"cut after the merge request":   {after: on(http.MethodPost, requests, cut)},
		"merge request refused":         {before: on(http.MethodPost, requests, 403)},
		"merge request answered by 502": {after: on(http.MethodPost, requests, 502)},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.gitlab.set(fail.before, fail.after)
			a := w.create("alice", 1)
			w.want(a, 503, "outcome_unknown")
			if a.header.Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
			w.gitlab.set(nil, nil)
			w.server = w.start()
			w.want(w.create("alice", 1), 202, "")
			w.once()
		})
	}
	cutOff := func(t *testing.T) *world {
		w := newWorld(t)
		w.gitlab.set(on(http.MethodPost, requests, cut), nil)
		w.want(w.create("alice", 1), 503, "outcome_unknown")
		w.gitlab.set(nil, nil)
		return w
	}
	t.Run("found by another request", func(t *testing.T) {
		w := cutOff(t)
		w.want(w.create("bob", 2), 200, "name_unavailable")
		a := w.create("alice", 3)
		w.want(a, 200, "change_in_progress")
		if a.message()["content"] != "A request for this Capacity is being submitted." {
			t.Errorf("%s", a.raw)
		}
		w.wantWrites(1) // and it is completed on its own
		w.deliver(1)
		w.once()
		w.want(w.create("alice", 1), 202, "")
		w.wantWrites(3)
	})
	t.Run("the limit was reached meanwhile", func(t *testing.T) {
		w := cutOff(t)
		w.want(w.send("alice", http.MethodPost, capacities, with("other", small), 2), 202, "")
		w.policy("alice", `{"max_open_changes":1,"kinds":{"namespace":{"max":{"cpu_millicores":1000}}}}`)
		w.want(w.create("alice", 1), 202, "")
	})
	t.Run("still cut off", func(t *testing.T) {
		w := cutOff(t)
		w.gitlab.set(on(http.MethodPost, requests, 500), nil)
		w.want(w.create("alice", 1), 503, "outcome_unknown")
	})
	t.Run("the commit is refused for good", func(t *testing.T) {
		w := newWorld(t)
		w.gitlab.set(on(http.MethodPost, commits, 400), nil)
		w.want(w.create("alice", 1), 502, "upstream_refused")
		if got := w.query("SELECT string_agg(status || ' ' || reason, ', ') FROM request"); got != "not_submitted main_changed, not_submitted main_changed" {
			t.Errorf("the checks were not made twice: %s", got)
		}
		w.gitlab.set(nil, nil)
		w.want(w.create("alice", 1), 202, "")
	})
}

// An agent that hangs up does not leave a branch without its merge request.
func TestAgentHangsUp(t *testing.T) {
	w := newWorld(t)
	ctx, hangUp := context.WithCancel(context.Background())
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			hangUp()
		}
		return 0
	}, nil)
	w.want(send(w.server, requestOf("alice", http.MethodPost, capacities, createA, key(1)).WithContext(ctx)), 202, "")
	w.wantWrites(2)
}

// The owner merges between the check and the commit.
func TestFileChangedMeanwhile(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			w.gitlab.edit(func() { w.gitlab.files["terraform/platform/capacity/team-a.json"] = `{}` })
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 200, "name_unavailable")
	if len(w.gitlab.branches) != 0 {
		t.Error("a branch was made")
	}
}

func TestLimitOnOpenChanges(t *testing.T) {
	for _, servers := range []int{1, 2} {
		t.Run(fmt.Sprint(servers, " servers"), func(t *testing.T) { limitOnOpenChanges(t, servers) })
	}
}

func limitOnOpenChanges(t *testing.T, n int) {
	w := newWorld(t)
	servers := []*Server{w.server, w.start()}[:n]
	name := func(i int) string { return with(fmt.Sprintf("n%d", i), small) }
	for i := range 4 {
		w.want(w.send("alice", http.MethodPost, capacities, name(i), i), 202, "")
	}
	w.gitlab.set(func(r *http.Request) int { // leave time for the other to pass the check
		if r.Method == http.MethodPost {
			time.Sleep(50 * time.Millisecond)
		}
		return 0
	}, nil)
	done := make(chan reply, 2)
	for i := range 2 {
		go func() {
			done <- send(servers[i%n], requestOf("alice", http.MethodPost, capacities, name(10+i), key(10+i)))
		}()
	}
	codes := map[string]int{}
	for range 2 {
		codes[(<-done).code()]++
	}
	if codes[""] != 1 || codes["too_many_changes"] != 1 {
		t.Errorf("two requests at the limit: %v", codes)
	}
	w.want(w.send("alice", http.MethodPost, capacities, name(20), 20), 200, "too_many_changes")
	w.want(w.send("bob", http.MethodPost, capacities, name(20), 20), 202, "")
	w.wantWrites(12)
	w.gitlab.merge(1)
	w.want(w.send("alice", http.MethodPost, capacities, name(20), 21), 200, "name_unavailable")
	w.want(w.send("alice", http.MethodPost, capacities, name(30), 22), 202, "")
}

// Two servers have no common lock: the database decides.
func TestTwoServers(t *testing.T) {
	for i := range 30 {
		w := newWorld(t)
		servers := []*Server{w.server, w.start()}
		agents := []string{"alice", []string{"alice", "bob"}[i%2]}
		keys := []string{key(1), key(1 + i%3)}
		done := make([]chan reply, 2)
		for n := range 2 {
			done[n] = make(chan reply, 1)
			go func() {
				done[n] <- send(servers[n], requestOf(agents[n], http.MethodPost, capacities, createA, keys[n]))
			}()
		}
		a, b := <-done[0], <-done[1]
		if len(w.gitlab.branches) != 1 || len(w.gitlab.requests) != 1 {
			t.Fatalf("%d branches and %d merge requests", len(w.gitlab.branches), len(w.gitlab.requests))
		}
		same := agents[0] == agents[1] && keys[0] == keys[1]
		accepted := 0
		for _, r := range []reply{a, b} {
			switch {
			case r.status == 202:
				accepted++
			case same || r.status != 200 || r.code() != "name_unavailable" && r.code() != "change_in_progress":
				t.Fatalf("round %d: %d %s", i, r.status, r.raw)
			}
		}
		if want := map[bool]int{true: 2, false: 1}[same]; accepted != want {
			t.Fatalf("round %d: %d accepted, want %d", i, accepted, want)
		}
	}
}

// GitLab makes two merge requests of a branch when two servers ask at the same instant, and
// can answer both with 409. They are one change.
func TestTwins(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(nil, func(r *http.Request) int {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/merge_requests") {
			return 0
		}
		w.gitlab.edit(func() {
			twin := *w.gitlab.requests[0]
			twin.number = 2
			w.gitlab.requests = append(w.gitlab.requests, &twin)
		})
		return 409
	})
	first := w.create("alice", 1)
	w.want(first, 202, "")
	w.gitlab.set(nil, nil)
	// The number stays the one of the receipt.
	change := func() string {
		c := w.get("alice", teamA).capacity()["change"].(map[string]any)
		return fmt.Sprint(c["number"], " ", c["state"])
	}
	if a := w.create("alice", 1); a.raw != first.raw || change() != "1 open" {
		t.Errorf("the receipt is %s, then %s, and the change %v", first.raw, a.raw, change())
	}
	w.policy("alice", `{"max_open_changes":2,"kinds":{"namespace":{"max":{"cpu_millicores":1000}}}}`) // there is one
	w.want(w.send("alice", http.MethodPost, capacities, with("b", small), 2), 202, "")
	w.gitlab.edit(func() { w.gitlab.requests[0].state = "closed" })
	w.follow()
	if w.wantPhase("requested awaiting_merge"); change() != "1 open" {
		t.Errorf("the open one does not count: %v", change())
	}
	w.gitlab.edit(func() { w.gitlab.apply = "pending" })
	w.gitlab.merge(2)
	w.follow()
	w.wantPhase("provisioning awaiting_execution")
	if change() != "1 merged" {
		t.Errorf("the merged one does not count: %v", change())
	}
}

func TestAudit(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.want(w.create("alice", 1), 202, "")
	w.want(w.send("alice", http.MethodPost, capacities, with("b", `{"cpu_millicores":2000,"memory_mib":512,"pods":5}`), 2), 200, "limit_exceeded")
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createA, "namespace", strings.Repeat("x", 500), 1), 3), 403, "forbidden")
	w.want(w.release("bob", 4), 200, "not_found")
	w.gitlab.set(on(http.MethodPost, "/repository/commits", cut), nil)
	w.want(w.send("bob", http.MethodPost, capacities, with("c", small), 5), 503, "outcome_unknown")
	w.gitlab.set(on(http.MethodPost, "/merge_requests", cut), nil)
	w.want(w.send("alice", http.MethodPost, capacities, with("d", small), 6), 503, "outcome_unknown")
	w.gitlab.set(nil, nil)
	w.want(w.send("bob", http.MethodPost, capacities, with("d", small), 7), 200, "name_unavailable")
	// Refused before the operation starts.
	stolen := requestOf("alice", http.MethodPut, teamA, bigger, key(8))
	stolen.Header.Set("UCP-Agent", fmt.Sprintf(`profile="%s/victim"`, profiles.URL))
	w.want(send(w.server, stolen), 403, "forbidden")
	if _, found := fetched.Load("/victim"); found {
		t.Error("the profile of another agent was fetched")
	}
	w.want(w.create("old", 9), 200, "capabilities_incompatible")
	w.want(w.release("nobody", 10), 401, "unauthorized")
	w.want(w.get("nobody", teamA), 401, "unauthorized") // not a write
	w.deliver(2)
	want := []string{
		"alice create namespace.team-a submitted 1",
		"alice create namespace.team-a replayed 1",
		"alice create namespace.b limit_exceeded <nil>",
		"alice create " + strings.Repeat("x", 100) + "... forbidden <nil>",
		"bob release namespace.team-a not_found <nil>",
		"bob create namespace.c outcome_unknown <nil>",
		"alice create namespace.d outcome_unknown <nil>",
		"bob create namespace.d name_unavailable <nil>",
		"alice change namespace.team-a forbidden <nil>",
		"old create  capabilities_incompatible <nil>",
		" release namespace.team-a unauthorized <nil>",
		"bob create namespace.c completed 2",
		"alice create namespace.d completed 3",
	}
	lines := w.logs.lines(t, "write")
	if len(lines) != len(want) {
		t.Fatalf("%d lines, want %d", len(lines), len(want))
	}
	for i, line := range lines {
		if got := fmt.Sprint(line["agent"], " ", line["action"], " ", line["capacity"], " ", line["outcome"], " ", line["merge_request"]); got != want[i] {
			t.Errorf("%q, want %q", got, want[i])
		}
		if line["request_id"] == nil || line["time"] == nil {
			t.Errorf("%v", line)
		}
	}
}

// TestSamples writes one real answer of each kind for scripts/ucp_test.sh, which checks them
// against the published schemas: once per version of the capability, with profiles that
// declare the versions up to that one, into the directory of that version.
func TestSamples(t *testing.T) {
	root := os.Getenv("A2P_SAMPLES")
	if root == "" {
		t.Skip("A2P_SAMPLES is not set: run scripts/ucp_test.sh")
	}
	for i, version := range ucp.Versions {
		t.Run(version, func(t *testing.T) {
			dir := filepath.Join(root, version)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			samples(t, dir, ucp.Versions[:i+1])
		})
	}
}

// samples writes the answers that agents get whose profiles declare these versions.
func samples(t *testing.T, dir string, versions []string) {
	declare(t, versions...)
	keep := func(schema, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, schema+"__"+name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := newWorld(t)
	inspect := func(name, phase string) {
		t.Helper()
		w.wantPhase(phase)
		keep("capacity_answer", name, w.get("alice", teamA).raw)
	}
	outcome := func(a reply, code string) {
		t.Helper()
		w.want(a, 200, code)
		keep("outcome", code, a.raw)
	}
	failure := func(a reply, status int, code string) {
		t.Helper()
		w.want(a, status, code)
		keep("error", fmt.Sprint(status, "-", code), a.raw)
	}
	keep("create_request", "namespace", createA)
	keep("change_request", "namespace", bigger)
	keep("release_request", "empty", `{}`)
	keep("kinds_answer", "alice", w.get("alice", "/v1/kinds").raw)
	keep("capacities_answer", "none", w.get("alice", capacities).raw)
	outcome(w.get("alice", teamA), "not_found")
	outcome(w.get("old", teamA), "capabilities_incompatible")
	keep("receipt_answer", "create", w.create("alice", 1).raw)
	outcome(w.change("alice", 2), "change_in_progress")
	outcome(w.create("bob", 2), "name_unavailable")
	w.policy("alice", `{"max_open_changes":1,"kinds":{"namespace":{"max":{"cpu_millicores":1000}}}}`)
	outcome(w.send("alice", http.MethodPost, capacities, with("b", small), 2), "too_many_changes")
	inspect("requested", "requested awaiting_merge")
	w.gitlab.edit(func() { w.gitlab.requests[0].plan = "" })
	inspect("requested-no-plan", "requested awaiting_merge")
	w.gitlab.edit(func() { w.gitlab.apply = "running" })
	w.gitlab.merge(1)
	w.follow()
	w.gitlab.set(func(*http.Request) int { return 500 }, nil)
	inspect("merged", "provisioning awaiting_execution")
	w.gitlab.set(nil, nil)
	inspect("provisioning", "provisioning executing")
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "failed" })
	inspect("failed", "failed execution_failed")
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "success" })
	inspect("drifted", "drifted differs_from_main")
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	inspect("ready", "ready observed")
	keep("capacities_answer", "one", w.get("alice", capacities).raw)
	w.kube.fail(500)
	inspect("unknown", "unknown "+reasonIn(versions[len(versions)-1], "kubernetes_unavailable"))
	w.kube.fail(0)
	outcome(w.send("alice", http.MethodPut, teamA, `{"parameters":`+small+`}`, 2), "no_change")
	outcome(w.send("alice", http.MethodPut, teamA, `{"parameters":{}}`, 2), "invalid_parameters")
	outcome(w.send("alice", http.MethodPut, teamA, `{"parameters":{"cpu_millicores":2000,"memory_mib":512,"pods":5}}`, 2), "limit_exceeded")
	keep("receipt_answer", "change", w.change("alice", 2).raw)
	inspect("open-change", "ready observed")
	w.gitlab.set(func(*http.Request) int { return 500 }, nil)
	w.exec("UPDATE capacity SET observed_at = now() - interval '4 minutes'")
	inspect("stale", "unknown observation_stale")
	w.gitlab.set(nil, nil)
	w.state(2, "closed")
	w.follow()
	inspect("refused-change", "ready observed")
	keep("receipt_answer", "release", w.release("alice", 3).raw)
	w.gitlab.edit(func() { w.gitlab.apply = "success" })
	w.gitlab.merge(3)
	w.follow()
	inspect("releasing", "releasing awaiting_provider")
	outcome(w.release("alice", 4), "already_released")
	w.kube.remove()
	inspect("released", "released resources_gone")
	keep("history_answer", "all", w.get("alice", teamA+"/history?limit=100").raw)
	keep("history_answer", "page", w.get("alice", teamA+"/history?limit=1").raw)

	failure(w.release("alice", 1), 409, "idempotency_key_reused")
	failure(send(w.server, requestOf("nobody", http.MethodGet, teamA, "", "")), 401, "unauthorized")
	failure(w.send("alice", http.MethodPost, capacities, `[]`, 9), 400, "invalid_request")
	failure(w.send("alice", http.MethodPut, capacities+"/other.x", `{"parameters":{}}`, 9), 403, "forbidden")
	failure(w.send("alice", http.MethodDelete, teamA, "", 9), 405, "method_not_allowed")
	failure(w.get("alice", "/v2"), 404, "not_found")
	failure(w.send("alice", http.MethodPost, capacities, `"`+strings.Repeat("a", bodyLimit)+`"`, 9), 413, "body_too_large")
	text := requestOf("alice", http.MethodPost, capacities, createA, key(9))
	text.Header.Set("Content-Type", "text/plain")
	failure(send(w.server, text), 415, "unsupported_media_type")
	w.gitlab.set(on(http.MethodPost, "/repository/commits", cut), nil)
	failure(w.create("alice", 9), 503, "outcome_unknown")
	w.gitlab.set(func(*http.Request) int { return 500 }, nil)
	failure(w.send("bob", http.MethodPost, capacities, with("other", small), 9), 503, "upstream_unavailable")
	w.gitlab.set(func(*http.Request) int { return 401 }, nil)
	failure(w.send("bob", http.MethodPost, capacities, with("other", small), 9), 502, "upstream_refused")
	w.server.gitlab = nil
	failure(w.send("bob", http.MethodPost, capacities, with("other", small), 9), 500, "internal_error")

	w = newGroupWorld(t)
	keep("create_request", "gitlab-group", createGroup)
	keep("kinds_answer", "gitlab-group", w.get("alice", "/v1/kinds").raw)
	keep("receipt_answer", "gitlab-group", w.send("alice", http.MethodPost, capacities, createGroup, 1).raw)
	w.gitlab.merge(1)
	keep("capacity_answer", "gitlab-group-unknown", w.group("unknown execution_unknown").raw)
	forget(w)
	w.taken()
	w.exec("UPDATE capacity SET next_observation_at = NULL")
	keep("capacity_answer", "gitlab-group-not-observed", w.group("unknown not_observed").raw)
	w.exec("UPDATE capacity SET next_observation_at = now()")
	w.argo(argo{compared: 2, own: "Synced"})
	w.crossplane("Data team", 1, 1, "True", "True")
	keep("capacity_answer", "gitlab-group-ready", w.group("ready observed").raw)

	w = newCacheWorld(t)
	keep("create_request", "cache", createCache)
	keep("kinds_answer", "cache", w.get("alice", "/v1/kinds").raw)
	keep("receipt_answer", "cache", w.send("alice", http.MethodPost, capacities, createCache, 1).raw)
	w.gitlab.merge(1)
	w.parent(2, "Synced")
	keep("capacity_answer", "cache-drifted", w.cache("drifted differs_from_main").raw)
	w.installed(installed{memory: 32, sync: "Synced", health: "Healthy"})
	keep("capacity_answer", "cache-ready", w.cache("ready observed").raw)

	// A redis, for the versions that have the kind: its connection is in the inspection only.
	if slices.Contains(versions, ucp.Version20261225) {
		w = newRedisWorld(t)
		declare(t, versions...)
		w.server = w.start()
		keep("create_request", "redis", createRedis)
		keep("kinds_answer", "redis", w.get("alice", "/v1/kinds").raw)
		keep("receipt_answer", "redis", w.send("alice", http.MethodPost, capacities, createRedis, 1).raw)
		keep("capacities_answer", "redis", w.get("alice", capacities).raw)
		keep("capacity_answer", "redis-requested", w.redis("requested awaiting_merge").raw)
		w.gitlab.merge(1)
		w.redisDelivered(2, "Synced")
		w.redisInstalled("Synced", "Progressing", nil)
		keep("capacity_answer", "redis-reconciling", w.redis("reconciling awaiting_provider").raw)
		w.redisInstalled("Synced", "Healthy", nil)
		keep("capacity_answer", "redis-ready", w.redis("ready observed").raw)
		for _, code := range []string{"limit_exceeded", "invalid_parameters"} { // a change of plan: the policy, then the kind
			a := w.send("alice", http.MethodPut, redisX, mediumRedis, 2)
			w.want(a, 200, code)
			keep("outcome", "redis-"+code, a.raw)
			w.policy("alice", bothPlans)
		}
		keep("receipt_answer", "redis-release", w.send("alice", http.MethodPost, redisX+"/release", "", 3).raw)
	}

	// The services that followed redis, for the same versions: a kind is data of an answer, and
	// what a later one says of itself fits the schemas as they were.
	for _, tt := range services {
		if !slices.Contains(versions, ucp.Version20261225) {
			break
		}
		s := newServiceWorld(t, tt.kind)
		declare(t, versions...)
		s.server = s.start()
		keep("create_request", tt.kind, s.creation("small"))
		keep("kinds_answer", tt.kind, s.get("alice", "/v1/kinds").raw)
		keep("receipt_answer", tt.kind, s.ready().raw)
		keep("capacity_answer", tt.kind+"-ready", s.read("ready observed").raw)
		// An attachment to it: the keys of its Secret are a list of strings, whatever they are.
		a := newAttachedWorld(t, tt.kind)
		declare(t, versions...)
		a.server = a.start()
		a.want(a.send("alice", http.MethodPost, capacities, attach("x", tt.kind+".orders", "team-a", "cache"), 1), 202, "")
		a.gitlab.merge(1)
		a.attachmentsDelivered(2, "Synced")
		a.attached(attached{phase: "Succeeded"})
		keep("capacity_answer", tt.kind+"-attachment-ready", a.attachment("ready observed").raw)
	}

	// An attachment, for the same versions: its connection names a Secret and its keys.
	if slices.Contains(versions, ucp.Version20261225) {
		w = newAttachmentWorld(t)
		declare(t, versions...)
		w.server = w.start()
		keep("create_request", "attachment", createAttachment)
		keep("change_request", "attachment", rotation(2))
		keep("kinds_answer", "attachment", w.get("alice", "/v1/kinds").raw)
		keep("receipt_answer", "attachment", w.send("alice", http.MethodPost, capacities, createAttachment, 1).raw)
		keep("capacities_answer", "attachment", w.get("alice", capacities).raw)
		keep("capacity_answer", "attachment-requested", w.attachment("requested awaiting_merge").raw)
		w.gitlab.merge(1)
		w.attachmentsDelivered(2, "Synced")
		w.attached(attached{phase: "Running", message: retrying})
		keep("capacity_answer", "attachment-reconciling", w.attachment("reconciling awaiting_provider").raw)
		w.attached(attached{phase: "Succeeded"})
		keep("capacity_answer", "attachment-ready", w.attachment("ready observed").raw)
		w.attached(attached{phase: "Succeeded", some: "Secret"})
		keep("capacity_answer", "attachment-repaired", w.attachment("degraded provider_error").raw)
		w.rotated(2)
		lower := w.send("alice", http.MethodPut, attachmentX, strings.Replace(rotation(1), "cache", "other", 1), 2)
		w.want(lower, 200, "invalid_parameters")
		keep("outcome", "attachment-invalid_parameters", lower.raw)
		keep("receipt_answer", "attachment-release", w.send("alice", http.MethodPost, attachmentX+"/release", "", 3).raw)
	}

	// Beside a Capacity of a kind that came with each later version, which alice requested with
	// a profile that declared it: every operation, whether these versions have the kind or not.
	for _, since := range ucp.Versions[1:] {
		t.Run("beside a kind of "+since, func(t *testing.T) { besideLater(t, keep, since, versions) })
	}
	a := refusedInUse(versions[len(versions)-1], &logBuffer{}, namedByAttachments)
	if a.status == 200 {
		outcome(a, "in_use")
	} else {
		w.want(a, 403, "forbidden")
		keep("error", "403-in_use", a.raw)
	}
}

func besideLater(t *testing.T, keep func(schema, name, content string), since string, versions []string) {
	addLater(t, since)
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", bothKinds)
	w.want(w.send("alice", http.MethodPost, capacities, createLater, 1), 202, "")
	w.want(w.create("alice", 2), 202, "")
	declare(t, versions...)
	w.server = w.start()
	if since != ucp.Version20261225 {
		all := keep
		keep = func(schema, name, content string) { all(schema, name+"-of-"+since, content) }
	}
	keep("kinds_answer", "beside-a-later-kind", w.get("alice", "/v1/kinds").raw)
	keep("capacities_answer", "beside-a-later-kind", w.get("alice", capacities).raw)
	for name, a := range map[string]reply{
		"inspect": w.get("alice", laterX),
		"history": w.get("alice", laterX+"/history"),
		"replay":  w.send("alice", http.MethodPost, capacities, createLater, 1),
		"change":  w.send("alice", http.MethodPut, laterX, changeLater, 3),
		"release": w.send("alice", http.MethodPost, laterX+"/release", "", 4),
	} {
		schema := map[string]string{"inspect": "capacity_answer", "history": "history_answer"}[name]
		switch {
		case a.status >= 400:
			schema = "error"
		case a.code() != "":
			schema = "outcome"
		case schema == "":
			schema = "receipt_answer"
		}
		keep(schema, "later-kind-"+name, a.raw)
	}
}
