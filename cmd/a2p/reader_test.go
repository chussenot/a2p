package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

var oneReaderToken = regexp.MustCompile(`^a2pr_[0-9a-f]{64}\n$`)

// The built command: a reader is made, listed, inspected, rotated and revoked, and no token is
// anywhere but once on stdout.
func TestReaderCommands(t *testing.T) {
	db := storetest.New(t)
	creation := []string{"reader", "create", "--name", "backstage", "--description", "shows the Capacities"}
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
	// works says whether the server finds a reader with this token.
	works := func(token string) bool {
		t.Helper()
		err := store.AsReader(t.Context(), server, token, func(*store.Reader, pgx.Tx) error { return nil })
		if err != nil && !errors.Is(err, store.ErrUnauthenticated) {
			t.Fatal(err)
		}
		return err == nil
	}

	var tokens []string
	// ok runs a command that must succeed, then searches for every token made so far.
	ok := func(args ...string) string {
		t.Helper()
		code, stdout, stderr := a2p(t, db.AdminFile, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
		}
		if args[1] == "create" || args[1] == "rotate-token" {
			if !oneReaderToken.MatchString(stdout) {
				t.Fatalf("%v: stdout is %q, want a token alone", args, stdout)
			}
			token := strings.TrimSpace(stdout)
			tokens = append(tokens, token)
			stdout = ""
			if !works(token) {
				t.Errorf("%v: the token does not work", args)
			}
		}
		content := rows(t, db)
		for _, token := range tokens {
			sum := sha256.Sum256([]byte(token))
			digest := hex.EncodeToString(sum[:])
			if !strings.Contains(content["reader_credential"], digest) {
				t.Errorf("%v: no credential has the digest of a token", args)
			}
			for where, text := range map[string]string{"stdout": stdout, "stderr": stderr, "events": content["event"], "agents' credentials": content["credential"]} {
				if strings.Contains(text, digest) {
					t.Errorf("%v: the digest of a token is in %s", args, where)
				}
			}
			content["stdout"], content["stderr"] = stdout, stderr
			secret := strings.TrimPrefix(token, "a2pr_")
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
		for table, content := range rows(t, db) {
			if content != before[table] {
				t.Errorf("%v: failed and changed %s", args, table)
			}
		}
	}
	inspect := func() (r store.ReaderRecord) {
		t.Helper()
		output := ok("reader", "inspect", "backstage", "--json")
		if err := json.Unmarshal([]byte(output), &r); err != nil || strings.Count(output, "\n") != 1 {
			t.Fatalf("%v: %s", err, output)
		}
		return r
	}
	// audited returns the events of this type, as a2p audit prints them.
	audited := func(eventType string) (events []store.Event) {
		t.Helper()
		for line := range strings.Lines(ok("audit", "--type", eventType, "--json")) {
			var e store.Event
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatalf("%v: %s", err, line)
			}
			if e.Type != eventType || e.Category != "administration" || e.ActorType != "administrator" || e.ActorID != db.AdminName ||
				e.RecordedBy != db.AdminName || e.AgentID != nil {
				t.Errorf("event = %s", line)
			}
			events = append(events, e)
		}
		return events
	}
	type act struct {
		ReaderID     string `json:"reader_id"`
		CredentialID string `json:"credential_id"`
		Ended        []struct {
			CredentialID string    `json:"credential_id"`
			At           time.Time `json:"at"`
		} `json:"ended"`
	}
	dataOf := func(e store.Event) (data act) {
		t.Helper()
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("%v: %s", err, e.Data)
		}
		return data
	}

	ok(creation...)
	fails("the name backstage belongs to another reader", creation...)
	fails("begin with neither rdr- nor agt-", "reader", "create", "--name", "rdr-backstage")
	fails("begin with neither rdr- nor agt-", "reader", "create", "--name", "agt-backstage")
	fails(`there is no reader "nobody"`, "reader", "inspect", "nobody")
	r := inspect()
	id := r.ID
	if !strings.HasPrefix(id, "rdr-") || r.Name != "backstage" || r.Status != store.Active || r.Description != "shows the Capacities" ||
		r.CreatedBy != db.AdminName || len(r.Credentials) != 1 {
		t.Errorf("record = %+v", r)
	}
	// Created: the trail has the administrator and the reader's id.
	if created := audited("reader.created"); len(created) != 1 || dataOf(created[0]).ReaderID != id || dataOf(created[0]).CredentialID != r.Credentials[0].ID {
		t.Errorf("reader.created: %+v", created)
	}

	ok("reader", "rotate-token", "backstage")
	if works(tokens[0]) {
		t.Error("the former token works after a rotation at once")
	}
	ok("reader", "rotate-token", "--overlap", "1h", id)
	if !works(tokens[1]) {
		t.Error("the former token does not work during the overlap")
	}
	fails("the overlap must be", "reader", "rotate-token", "backstage", "--overlap", "169h")
	// Rotation in the trail: the new credential, and the one that ends with its time.
	r = inspect()
	rotated := audited("reader.credential_created")
	if len(r.Credentials) != 3 || len(rotated) != 2 {
		t.Fatalf("%d credentials and %d rotations", len(r.Credentials), len(rotated))
	}
	for i, e := range rotated {
		data, former, made := dataOf(e), r.Credentials[i], r.Credentials[i+1]
		end := former.RevokedAt
		if i == 1 {
			end = former.ExpiresAt
		}
		if data.ReaderID != id || data.CredentialID != made.ID || len(data.Ended) != 1 || data.Ended[0].CredentialID != former.ID ||
			end == nil || !data.Ended[0].At.Equal(*end) {
			t.Errorf("rotation %d: %s, with the credentials %+v", i, e.Data, r.Credentials)
		}
	}
	if left := time.Until(*r.Credentials[1].ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("the former token ends in %v", left)
	}

	if out := ok("reader", "list"); !strings.Contains(out, id) || !strings.Contains(out, "active") || strings.Contains(out, "OWNER") {
		t.Errorf("list = %s", out)
	}
	ok("reader", "revoke", "backstage")
	for _, token := range tokens {
		if works(token) {
			t.Error("a token of a revoked reader works")
		}
	}
	// Revoked: final, and no rotation.
	fails("reader backstage is revoked, which is final", "reader", "rotate-token", "backstage")
	fails("reader backstage is revoked, which is final", "reader", "rotate-token", id, "--overlap", "1h")
	fails("reader backstage is revoked, which is final", "reader", "revoke", "backstage")
	revoked := audited("reader.revoked")
	if len(revoked) != 1 || dataOf(revoked[0]).ReaderID != id || len(dataOf(revoked[0]).Ended) != 2 ||
		dataOf(revoked[0]).Ended[0].CredentialID != r.Credentials[1].ID || dataOf(revoked[0]).Ended[1].CredentialID != r.Credentials[2].ID {
		t.Errorf("reader.revoked: %+v", revoked)
	}

	// What list and inspect print of a revoked reader: what they print of an agent, without
	// owner, policy, profile and last use.
	if out := ok("reader", "list"); !strings.Contains(out, "backstage  revoked  "+id) {
		t.Errorf("list = %s", out)
	}
	if out := ok("reader", "list", "--json"); !strings.HasPrefix(out, `{"id":"`+id+`","name":"backstage","description":"shows the Capacities","status":"revoked"`) {
		t.Errorf("list --json = %s", out)
	}
	out := ok("reader", "inspect", id)
	for _, want := range []string{id, "backstage", "revoked", "shows the Capacities", r.Credentials[2].ID, "reader.created", "reader.credential_created", "reader.revoked", db.AdminName} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect has no %s:\n%s", want, out)
		}
	}
	for _, absent := range []string{"owner", "profile", "POLICY", "LAST USED"} {
		if strings.Contains(out, absent) {
			t.Errorf("inspect has %s:\n%s", absent, out)
		}
	}
	record := ok("reader", "inspect", id, "--json")
	for _, absent := range []string{"owner", "profile", "policy", "last_used_at", "digest"} {
		if strings.Contains(record, `"`+absent) {
			t.Errorf("inspect --json has %s: %s", absent, record)
		}
	}
	// A reader is no agent for the commands of agents.
	fails(`there is no agent "backstage"`, "agent", "inspect", "backstage")
	fails(`there is no agent "`+id+`"`, "agent", "rotate-token", id)
	if out := ok("agent", "list"); strings.Contains(out, "backstage") {
		t.Errorf("agent list = %s", out)
	}
}

func TestReaderCommandsWithTheServersConnection(t *testing.T) {
	db := storetest.New(t)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	if code, _, stderr := a2p(t, db.AdminFile, "reader", "create", "--name", "backstage"); code != 0 {
		t.Fatal(stderr)
	}
	before := rows(t, db)
	for _, args := range [][]string{
		{"create", "--name", "other"}, {"list"}, {"inspect", "backstage"}, {"rotate-token", "backstage"}, {"revoke", "backstage"},
	} {
		code, stdout, stderr := a2p(t, db.ServerFile, append([]string{"reader"}, args...)...)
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
