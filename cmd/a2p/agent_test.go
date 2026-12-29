package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// With this variable, the test binary is the command a2p, in a process of its own.
const asCommand = "A2P_TEST_COMMAND"

// With this one too, a2p has a kind of this name, and no module for it.
const withKind = "A2P_TEST_KIND"

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) != "" {
		if kind := os.Getenv(withKind); kind != "" {
			capacity.Add(&capacity.Kind{Name: kind})
		}
		main()
	}
	os.Exit(m.Run())
}

// a2p runs the command with a connection string and returns its exit code and its outputs.
func a2p(t *testing.T, file string, args ...string) (int, string, string) {
	t.Helper()
	command := exec.Command(os.Args[0], args...)
	// The race detector would otherwise wait a second at each exit.
	command.Env = append(os.Environ(), asCommand+"=1", "A2P_DATABASE_URL_FILE="+file, "GORACE=atexit_sleep_ms=0")
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatal(err)
		}
	}
	return command.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func write(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "file.json")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// rows is each row of each table as text, bytes in hexadecimal, by table.
func rows(t *testing.T, db *storetest.Database) map[string]string {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), db.URL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	result, _ := conn.Query(t.Context(), "SELECT tablename FROM pg_tables WHERE schemaname = 'public'")
	tables, err := pgx.CollectRows(result, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, table := range tables {
		var content string
		if err := conn.QueryRow(t.Context(), "SELECT coalesce(string_agg(to_jsonb(r)::text, E'\\n'), '') FROM "+table+" r").Scan(&content); err != nil {
			t.Fatal(err)
		}
		all[table] = content
	}
	return all
}

var oneToken = regexp.MustCompile(`^a2p_[0-9a-f]{64}\n$`)

const limited = `{"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}}}`

func TestAgentCommands(t *testing.T) {
	db := storetest.New(t)
	policy := write(t, limited)
	creation := []string{"agent", "create", "--name", "alice", "--owner", "Team A", "--profile", "https://alice.example/", "--policy", policy}
	if code, _, stderr := a2p(t, db.AdminFile, creation...); code != 1 || !strings.Contains(stderr, "a2p database migrate") {
		t.Errorf("before the migration: exit %d, %s", code, stderr)
	}
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	server, err := store.Open(t.Context(), db.ServerFile, sources)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	var tokens []string
	// ok runs a command that must succeed, then searches for every token made so far.
	ok := func(args ...string) string {
		t.Helper()
		code, stdout, stderr := a2p(t, db.AdminFile, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
		}
		if args[1] == "create" || args[1] == "rotate-token" {
			if !oneToken.MatchString(stdout) {
				t.Fatalf("%v: stdout is %q, want a token alone", args, stdout)
			}
			token := strings.TrimSpace(stdout)
			tokens = append(tokens, token)
			stdout = ""
			if _, err := store.Authenticate(t.Context(), server, token); err != nil {
				t.Errorf("%v: the token does not work: %v", args, err)
			}
		}
		content := rows(t, db)
		for _, token := range tokens {
			sum := sha256.Sum256([]byte(token))
			digest := hex.EncodeToString(sum[:])
			if !strings.Contains(content["credential"], digest) {
				t.Errorf("%v: no credential has the digest of a token", args)
			}
			for where, text := range map[string]string{"stdout": stdout, "stderr": stderr, "events": content["event"]} {
				if strings.Contains(text, digest) {
					t.Errorf("%v: the digest of a token is in %s", args, where)
				}
			}
			content["stdout"], content["stderr"] = stdout, stderr
			secret := strings.TrimPrefix(token, "a2p_")
			for where, text := range content {
				if strings.Contains(text, secret) || strings.Contains(text, hex.EncodeToString([]byte(secret))) {
					t.Errorf("%v: a token is in %s", args, where)
				}
			}
		}
		return stdout
	}
	fails := func(want string, args ...string) {
		t.Helper()
		before := rows(t, db)
		code, stdout, stderr := a2p(t, db.AdminFile, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want 1 and %q", args, code, stdout, stderr, want)
		}
		if after := rows(t, db); after["agent"] != before["agent"] || after["event"] != before["event"] || after["policy"] != before["policy"] || after["credential"] != before["credential"] {
			t.Errorf("%v: failed and changed something", args)
		}
	}
	inspect := func() (r store.AgentRecord) {
		t.Helper()
		output := ok("agent", "inspect", "alice", "--json")
		if err := json.Unmarshal([]byte(output), &r); err != nil || strings.Count(output, "\n") != 1 {
			t.Fatalf("%v: %s", err, output)
		}
		return r
	}

	ok(creation...)
	fails("the name alice belongs to another agent", creation...)
	id := inspect().ID

	// What only the configuration of a server knows is accepted, and said: it can be a typing error.
	const said = "updated alice\nplacements: local, locla\nredis.tiny is not a plan of a2p itself: it opens something only where a configuration offers it\n"
	if out := ok("agent", "update", "alice", "--owner", "Team B", "--description", "builds", "--policy", write(t, `{"max_open_changes": 2, "placements": ["local", "locla"],
		"kinds": {"namespace": {"max": {"cpu_millicores": 500}}, "redis": {"values": {"plan": ["small", "tiny"]}}}}`)); out != said {
		t.Errorf("stdout = %q", out)
	}
	fails("placements is an empty list", "agent", "update", "alice", "--policy", write(t, `{"placements": [], "kinds": {"namespace": {}}}`))
	if out := ok("agent", "update", "alice", "--owner", "Team B"); out != "nothing to change\n" {
		t.Errorf("stdout = %q", out)
	}
	fails("no such file", "agent", "update", "alice", "--policy", "") // a shell's unset variable
	fails("cpu_milicores", "agent", "update", "alice", "--policy", write(t, `{"kinds": {"namespace": {"max": {"cpu_milicores": 500}}}}`))
	fails("no listed values", "agent", "update", "alice", "--policy", write(t, `{"kinds": {"namespace": {"values": {"cpu_millicores": ["500"]}}}}`))
	fails(`no listed values for "rotation"`, "agent", "update", "alice", "--policy", write(t, `{"kinds": {"attachment": {"values": {"rotation": ["1"]}}}}`))
	fails(`there is no agent "nobody"`, "agent", "inspect", "nobody")

	ok("agent", "update", "alice", "--name", "carol")
	fails(`there is no agent "alice"`, "agent", "inspect", "alice")
	fails("lower-case", "agent", "update", "carol", "--name", "")
	if out := ok("agent", "update", "carol", "--name", "alice"); out != "updated carol\n" {
		t.Errorf("stdout = %q", out)
	}

	ok("agent", "rotate-token", "alice")
	if _, err := store.Authenticate(t.Context(), server, tokens[0]); !errors.Is(err, store.ErrUnauthenticated) {
		t.Errorf("the former token: %v", err)
	}
	ok("agent", "rotate-token", "--overlap", "1h", id)
	if _, err := store.Authenticate(t.Context(), server, tokens[1]); err != nil {
		t.Errorf("the former token, during the overlap: %v", err)
	}
	fails("the overlap must be", "agent", "rotate-token", "alice", "--overlap", "169h")
	r := inspect()
	ok("agent", "revoke-token", "alice", r.Credentials[1].ID)
	fails("no valid credential", "agent", "revoke-token", "alice", r.Credentials[1].ID)
	ok("agent", "suspend", "alice")
	ok("agent", "reactivate", "alice")
	if out := ok("agent", "list"); !strings.Contains(out, id) || !strings.Contains(out, "Team B") {
		t.Errorf("list = %s", out)
	}
	if out := ok("agent", "list", "--json"); !strings.HasPrefix(out, `{"id":"`+id+`","name":"alice"`) {
		t.Errorf("list --json = %s", out)
	}
	ok("agent", "revoke", "alice")
	fails("revoked, which is final", "agent", "reactivate", "alice")

	r = inspect()
	if r.ID != id || r.Status != store.Revoked || r.Owner != "Team B" || r.PolicyVersion != 2 || len(r.Policies) != 2 || len(r.Credentials) != 3 {
		t.Errorf("record = %+v", r)
	}
	want := "agent.created policy.changed credential.created agent.updated policy.changed agent.updated agent.updated credential.created credential.revoked " +
		"credential.created credential.expiring credential.revoked agent.suspended agent.reactivated agent.revoked credential.revoked"
	var got []string
	for _, e := range r.Events {
		got = append(got, e.Type)
		if e.ID == 0 || e.At.IsZero() || e.Category != "administration" || e.ActorType != "administrator" || e.ActorID != db.AdminName ||
			e.RecordedBy != db.AdminName || e.Source != "a2p" || e.AgentID == nil || *e.AgentID != id {
			t.Errorf("event = %+v", e)
		}
	}
	if strings.Join(got, " ") != want {
		t.Errorf("events = %v\nwant %s", got, want)
	}
	out := ok("agent", "inspect", "alice")
	for _, want := range []string{id, r.Credentials[2].ID, `"cpu_millicores":500`, "credential.expiring", db.AdminName} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect has no %s:\n%s", want, out)
		}
	}
}

func TestAgentCommandsWithTheServersConnection(t *testing.T) {
	db := storetest.New(t)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	before := rows(t, db)
	for _, args := range [][]string{
		{"create", "--name", "alice", "--owner", "x", "--profile", "https://alice.example/", "--policy", write(t, limited)},
		{"list"}, {"suspend", "alice"}, {"import", "--config", write(t, "{}")},
	} {
		code, stdout, stderr := a2p(t, db.ServerFile, append([]string{"agent"}, args...)...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "a2p_server is not an administrator") {
			t.Errorf("%v: exit %d, %q, %q", args, code, stdout, stderr)
		}
	}
	for table, content := range rows(t, db) {
		if content != before[table] {
			t.Errorf("%s changed: %s", table, content)
		}
	}
}

func TestAgentImport(t *testing.T) {
	db := storetest.New(t)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	entry := func(name, token, more string) string {
		sum := sha256.Sum256([]byte(token))
		return `{"name": "` + name + `", "token_sha256": "` + strings.ToUpper(hex.EncodeToString(sum[:])) + `", "profile": "https://` + name + `.example/", ` + more + `}`
	}
	config := func(agents ...string) string {
		return write(t, `{"listen": "127.0.0.1:1", "agents": [`+strings.Join(agents, ", ")+`]}`)
	}
	alice := entry("alice", "former-a", `"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}}`)
	bob := entry("bob", "former-b", `"max_open_changes": 2, "kinds": {"cache": {}}`)
	for want, file := range map[string]string{
		"cpu_milicores": config(alice, entry("bob", "former-b", `"kinds": {"namespace": {"max": {"cpu_milicores": 1000}}}`)),
		"max_open":      config(alice, entry("bob", "former-b", `"max_open": 2, "kinds": {"cache": {}}`)),
		"has no agents": config(),
		"token_sha256":  config(alice, `{"name": "bob", "token_sha256": "00", "profile": "https://bob.example/", "kinds": {"cache": {}}}`),
	} {
		if code, _, stderr := a2p(t, db.AdminFile, "agent", "import", "--config", file); code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("exit %d, %q, want 1 and %s", code, stderr, want)
		}
	}
	if content := rows(t, db); content["agent"] != "" {
		t.Errorf("a refused import left %s", content["agent"])
	}

	file := config(alice, bob)
	if code, stdout, stderr := a2p(t, db.AdminFile, "agent", "import", "--config", file); code != 0 || stdout != "imported alice\nimported bob\n" {
		t.Fatalf("exit %d, %q, %q", code, stdout, stderr)
	}
	before := rows(t, db)
	if code, stdout, stderr := a2p(t, db.AdminFile, "agent", "import", "--config", file); code != 0 || stdout != "nothing to import\n" {
		t.Errorf("again: exit %d, %q, %q", code, stdout, stderr)
	}
	for table, content := range rows(t, db) {
		if content != before[table] {
			t.Errorf("the second import changed %s", table)
		}
	}

	server, err := store.Open(t.Context(), db.ServerFile, sources)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	a, err := store.Authenticate(t.Context(), server, "former-a")
	if err != nil || a.Name != "alice" || a.Policy.MaxOpenChanges != 5 || a.Policy.Kinds["namespace"].Max["cpu_millicores"] != 1000 {
		t.Errorf("alice = %+v, %v", a, err)
	}
	b, err := store.Authenticate(t.Context(), server, "former-b")
	if err != nil || b.Name != "bob" || b.Policy.MaxOpenChanges != 2 || len(b.Policy.Kinds) != 1 {
		t.Errorf("bob = %+v, %v", b, err)
	}
}

func TestVisible(t *testing.T) {
	for text, want := range map[string]string{
		`{"reason": "é"}`: `{"reason": "é"}`,
		"x\n5\toperator":  `"x\n5\toperator"`,
		"\x1b[2K":         `"\x1b[2K"`,
		"a\u009bb\u202ec": `"a\u009bb\u202ec"`,
	} {
		if got := visible(text); got != want {
			t.Errorf("%q is shown as %s", text, got)
		}
	}
}
