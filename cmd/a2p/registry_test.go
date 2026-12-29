package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store/storetest"
)

func TestRegistryImport(t *testing.T) {
	db := storetest.New(t)
	digest := strings.Repeat("ab", 32)
	record := capacity.Record{
		Capacity: "namespace.team-a", Kind: "namespace", Name: "team-a", Action: capacity.Create, Agent: "alice",
		Parameters: capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, Request: digest, Fingerprint: digest,
	}
	var status atomic.Int64
	status.Store(http.StatusOK)
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(status.Load()))
		switch strings.TrimPrefix(r.URL.Path, "/api/v4/projects/7") {
		case "/merge_requests":
			_ = json.NewEncoder(w).Encode([]any{
				map[string]any{
					"iid": 1, "state": "opened", "source_branch": "a2p/namespace/team-a/1", "target_branch": "main", "description": record.Description(""),
					"author": map[string]any{"username": "a2p-server"}, "created_at": "2026-12-24T10:00:00Z", "updated_at": "2026-12-24T10:00:00Z",
				},
				map[string]any{"iid": 2, "target_branch": "other", "author": map[string]any{"username": "a2p-server"}},
			})
		case "/merge_requests/44":
			fmt.Fprint(w, "{}")
		case "/merge_requests/1/commits":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "c1", "message": record.CommitMessage()}})
		default:
			fmt.Fprint(w, "[]")
		}
	}))
	defer gitlab.Close()
	token := write(t, "gitlab-secret")
	config := write(t, fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
		"gitlab":{"url":%q,"project_id":7,"username":"a2p-server","token_file":%q},
		"kubernetes":{"url":"https://kubernetes.example","ca_file":"not-read","token_file":%q},
		"database":{"url_file":"not-read"}}`, gitlab.URL, token, token))

	// check runs the command and wants some text on each output.
	check := func(wantCode int, wantStdout, wantStderr string, args ...string) {
		t.Helper()
		code, stdout, stderr := a2p(t, db.AdminFile, append([]string{"registry"}, args...)...)
		if code != wantCode || !strings.Contains(stdout, wantStdout) || !strings.Contains(stderr, wantStderr) || wantStdout == "" && stdout != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want %d, %q, %q", args, code, stdout, stderr, wantCode, wantStdout, wantStderr)
		}
		if password, _ := db.URL.User.Password(); strings.Contains(stdout+stderr, "gitlab-secret") || strings.Contains(stdout+stderr, "postgres://") || strings.Contains(stdout+stderr, password+"@") {
			t.Errorf("%v shows a secret: %q, %q", args, stdout, stderr)
		}
	}
	for _, args := range [][]string{{}, {"import"}, {"export", "--config", config}, {"--config", config}, {"import", "--config", config, "alice"}, {"import", "--config", config, "--yes"},
		{"import", "--config", config, "--agent", "alice"}, {"import", "--config", config, "--agent", "alice=x", "--agent", "alice=y"}} {
		check(2, "", "Usage:", args...)
	}
	imported := []string{"import", "--config", config}
	check(1, "", "a2p database migrate", imported...)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	check(1, "", `names the agent "alice"`, imported...)
	if code, _, stderr := a2p(t, db.AdminFile, "agent", "create", "--name", "alice", "--owner", "x", "--profile", "https://alice.example/", "--policy", write(t, limited)); code != 0 {
		t.Fatal(stderr)
	}

	check(1, "", `there is no agent "agt-x", given for alice`, append(imported, "--agent", "alice=agt-x")...)

	before := rows(t, db)
	status.Store(http.StatusUnauthorized)
	check(1, "", "/api/v4/projects/7/merge_requests", append(imported, "--apply")...)
	status.Store(http.StatusOK)
	check(0, "create of namespace.team-a by alice, submitted, from merge request 1\nnothing was recorded: --apply does it\n",
		"not as in GitLab: merge request 2 is not one of the server into main\n", imported...)
	for table, content := range rows(t, db) {
		if content != before[table] {
			t.Errorf("%s changed without --apply: %s", table, content)
		}
	}
	check(0, "from merge request 1\nrecorded\n", "", append(imported, "--apply")...)
	if got := rows(t, db)["request"]; !strings.Contains(got, `"status": "submitted"`) {
		t.Errorf("the requests are %s", got)
	}
	check(0, "nothing to record\n", "", append(imported, "--apply")...)

	// The server's role chose the name of this one.
	storetest.Exec(t, db.URL, `INSERT INTO capacity (uid, kind, name, agent_id) SELECT 'cap-x', 'namespace', E'x\nrecorded\033[2K', id FROM agent;
		INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, status, branch, project_id, merge_request)
		SELECT 'req-x', 'cap-x', id, id, 'release', 'submitted', 'x', 7, 44 FROM agent`)
	check(0, `release of namespace.x\nrecorded\x1b[2K by alice, rejected`, "", imported...)
}
