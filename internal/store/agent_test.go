package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// registry is a migrated database, seen by an administrator and by the server.
func registry(t *testing.T) (db *storetest.Database, admin, server *pgxpool.Pool) {
	t.Helper()
	db = storetest.New(t)
	admin = openAdmin(t, db.AdminFile)
	if _, err := store.Migrate(t.Context(), admin); err != nil {
		t.Fatal(err)
	}
	return db, admin, open(t, db.ServerFile)
}

func cpu(limit int) *capacity.Policy {
	return &capacity.Policy{MaxOpenChanges: 5, Kinds: map[string]capacity.Limits{"namespace": {Max: map[string]int{"cpu_millicores": limit}}}}
}

func draft(name string) store.Agent {
	return store.Agent{Name: name, Owner: "Team A", Description: "tests", Profile: "https://" + name + ".example/profile.json", Policy: cpu(1000)}
}

func create(t *testing.T, admin *pgxpool.Pool, name string) (*store.Agent, string) {
	t.Helper()
	a, token, err := store.CreateAgent(t.Context(), admin, draft(name))
	if err != nil {
		t.Fatal(err)
	}
	return a, token
}

func inspect(t *testing.T, admin *pgxpool.Pool, agent string) *store.AgentRecord {
	t.Helper()
	r, err := store.InspectAgent(t.Context(), admin, agent)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func update(t *testing.T, admin *pgxpool.Pool, agent string, c store.AgentChanges) {
	t.Helper()
	if changed, err := store.UpdateAgent(t.Context(), admin, agent, c); err != nil || !changed {
		t.Fatalf("changed = %v, %v", changed, err)
	}
}

func rotate(t *testing.T, admin *pgxpool.Pool, agent string, overlap time.Duration) string {
	t.Helper()
	token, err := store.RotateToken(t.Context(), admin, agent, overlap)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func setStatus(t *testing.T, admin *pgxpool.Pool, agent, status string) {
	t.Helper()
	if err := store.SetAgentStatus(t.Context(), admin, agent, status); err != nil {
		t.Fatal(err)
	}
}

// accepted authenticates with the server's role, and returns nil when the token is refused.
func accepted(t *testing.T, server *pgxpool.Pool, token string) *store.Agent {
	t.Helper()
	a, err := store.Authenticate(t.Context(), server, token)
	if err != nil && !errors.Is(err, store.ErrUnauthenticated) {
		t.Fatal(err)
	}
	return a
}

func types(events []store.Event) []string {
	var all []string
	for _, e := range events {
		all = append(all, e.Type)
	}
	return all
}

func text(v string) *string { return &v }

func TestAgentCreated(t *testing.T) {
	db, admin, server := registry(t)
	a, token := create(t, admin, "alice")
	if !strings.HasPrefix(a.ID, "agt-") || len(a.ID) != 36 || !capacity.ValidAgent(a.ID) {
		t.Errorf("id = %q", a.ID)
	}
	r := inspect(t, admin, "alice")
	if r.ID != a.ID || r.Status != store.Active || r.Owner != "Team A" || r.CreatedBy != db.AdminName || time.Since(r.CreatedAt) > time.Minute {
		t.Errorf("record = %+v", r.Agent)
	}
	if want := []string{store.AgentCreated, store.PolicyChanged, store.CredentialCreated}; !slices.Equal(types(r.Events), want) {
		t.Errorf("events = %v, want %v", types(r.Events), want)
	}
	if secret, err := hex.DecodeString(strings.TrimPrefix(token, "a2p_")); err != nil || len(secret) != 32 {
		t.Errorf("the token has not 256 bits: %v", err)
	}

	got := accepted(t, server, token)
	if got == nil || got.ID != a.ID || got.Policy.Kinds["namespace"].Max["cpu_millicores"] != 1000 || got.PolicyVersion != 1 {
		t.Errorf("authenticated = %+v", got)
	}
	if used := inspect(t, admin, a.ID).Credentials[0].LastUsedAt; used == nil || time.Since(*used) > 2*time.Minute || used.Second() != 0 {
		t.Errorf("last used at %v", used)
	}
	for _, other := range []string{"", "a2p_", token[:len(token)-1], token + "0", r.Credentials[0].ID, digest(token)} {
		if accepted(t, server, other) != nil {
			t.Errorf("%q was accepted", other)
		}
	}
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func TestAgentRefused(t *testing.T) {
	_, admin, _ := registry(t)
	create(t, admin, "alice")
	gone, _ := create(t, admin, "gone")
	setStatus(t, admin, gone.ID, store.Revoked)
	before := everything(t, admin)
	for want, spoil := range map[string]func(*store.Agent){
		"the name alice belongs":                   func(a *store.Agent) { a.Name = "alice" },
		"the name gone belongs":                    func(a *store.Agent) { a.Name = "gone" },
		"the profile https://alice.example/":       func(a *store.Agent) { a.Profile = "https://alice.example/profile.json" },
		"the profile https://gone.example/":        func(a *store.Agent) { a.Profile = "https://gone.example/profile.json" },
		"must not begin with agt-":                 func(a *store.Agent) { a.Name = "agt-1" },
		"lower-case":                               func(a *store.Agent) { a.Name = "Bob" },
		"the owner must have 1 to 200 characters":  func(a *store.Agent) { a.Owner = "" },
		"on one line":                              func(a *store.Agent) { a.Owner = "a\nb" },
		"the description must have at most 200 ch": func(a *store.Agent) { a.Description = strings.Repeat("a", 201) },
		"https address":                            func(a *store.Agent) { a.Profile = "http://bob.example/" },
		"the policy is missing":                    func(a *store.Agent) { a.Policy = nil },
		"below its minimum":                        func(a *store.Agent) { a.Policy = cpu(1) },
	} {
		a := draft("bob")
		spoil(&a)
		if _, _, err := store.CreateAgent(t.Context(), admin, a); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
	for _, c := range []store.AgentChanges{{Profile: text("https://gone.example/profile.json")}, {Name: text("gone")}, {Owner: text("")}, {Policy: &capacity.Policy{}}} {
		if _, err := store.UpdateAgent(t.Context(), admin, "alice", c); err == nil {
			t.Errorf("%+v was accepted", c)
		}
	}
	if after := everything(t, admin); after != before {
		t.Errorf("something was recorded:\n%s\nbefore:\n%s", after, before)
	}
}

// everything is each row of each table.
func everything(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	var all strings.Builder
	for _, table := range list(t, admin, "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1") {
		for _, row := range list(t, admin, "SELECT to_jsonb(r)::text FROM "+table+" r ORDER BY 1") {
			fmt.Fprintln(&all, table, row)
		}
	}
	return all.String()
}

func TestAgentRenamed(t *testing.T) {
	_, admin, server := registry(t)
	a, token := create(t, admin, "alice")
	update(t, admin, "alice", store.AgentChanges{Name: text("carol")})
	r := inspect(t, admin, "carol")
	if r.ID != a.ID || len(r.Events) != 4 || r.PolicyVersion != 1 {
		t.Errorf("record = %+v", r)
	}
	var data struct{ Before, After struct{ Name, Owner string } }
	if err := json.Unmarshal(r.Events[3].Data, &data); err != nil || r.Events[3].Type != store.AgentUpdated ||
		data.Before.Name != "alice" || data.After.Name != "carol" || data.After.Owner != "Team A" {
		t.Errorf("event = %+v, %v", r.Events[3], err)
	}
	if got := accepted(t, server, token); got == nil || got.ID != a.ID || got.Name != "carol" {
		t.Errorf("authenticated = %+v", got)
	}
	second := draft("alice")
	second.Profile = "https://second.example/"
	if other, _, err := store.CreateAgent(t.Context(), admin, second); err != nil || other.ID == a.ID {
		t.Errorf("another agent with the former name: %+v, %v", other, err)
	}
}

func TestPolicyVersions(t *testing.T) {
	db, admin, server := registry(t)
	_, token := create(t, admin, "alice")
	update(t, admin, "alice", store.AgentChanges{Policy: cpu(500)})
	if got := accepted(t, server, token); got.PolicyVersion != 2 || got.Policy.Kinds["namespace"].Max["cpu_millicores"] != 500 {
		t.Errorf("in force: %+v", got)
	}
	r := inspect(t, admin, "alice")
	if len(r.Policies) != 2 || r.Policies[0].Document.Kinds["namespace"].Max["cpu_millicores"] != 1000 || r.Policies[1].CreatedBy != db.AdminName {
		t.Errorf("versions = %+v", r.Policies)
	}
	type version struct {
		Version  int
		Document capacity.Policy
	}
	var data struct{ Before, After version }
	event := r.Events[len(r.Events)-1]
	if err := json.Unmarshal(event.Data, &data); err != nil || event.Type != store.PolicyChanged || event.ActorID != db.AdminName ||
		data.Before.Version != 1 || data.Before.Document.Kinds["namespace"].Max["cpu_millicores"] != 1000 ||
		data.After.Version != 2 || data.After.Document.Kinds["namespace"].Max["cpu_millicores"] != 500 {
		t.Errorf("event = %+v, %s, %v", event, event.Data, err)
	}

	if changed, err := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Policy: cpu(500), Owner: text("Team A")}); err != nil || changed {
		t.Errorf("the same values: changed = %v, %v", changed, err)
	}
	typo := &capacity.Policy{MaxOpenChanges: 5, Kinds: map[string]capacity.Limits{"namespace": {Max: map[string]int{"cpu_milicores": 9000}}}}
	if _, err := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Policy: typo}); err == nil || !strings.Contains(err.Error(), "cpu_milicores") {
		t.Errorf("typing error: %v", err)
	}
	if after := inspect(t, admin, "alice"); after.PolicyVersion != 2 || len(after.Policies) != 2 || len(after.Events) != len(r.Events) || !after.UpdatedAt.Equal(r.UpdatedAt) {
		t.Errorf("something changed: %+v", after)
	}
	opened := cpu(500)
	opened.Placements = []string{"local", "local-b"}
	update(t, admin, "alice", store.AgentChanges{Policy: opened})
	if got := accepted(t, server, token); got.PolicyVersion != 3 || !slices.Equal(got.Policy.Placements, opened.Placements) {
		t.Errorf("placements alone are no change: %+v", got.Policy)
	}
}

func TestTokenRotated(t *testing.T) {
	db, admin, server := registry(t)
	a, first := create(t, admin, "alice")
	second := rotate(t, admin, "alice", 0)
	if accepted(t, server, first) != nil || accepted(t, server, second) == nil {
		t.Error("without an overlap, the new token alone must work")
	}
	third := rotate(t, admin, "alice", time.Hour)
	if accepted(t, server, second) == nil || accepted(t, server, third) == nil {
		t.Error("with an overlap, both tokens must work")
	}
	r := inspect(t, admin, "alice")
	if r.ID != a.ID || r.PolicyVersion != 1 || len(r.Credentials) != 3 {
		t.Errorf("record = %+v", r)
	}
	if left := time.Until(*r.Credentials[1].ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("the former token ends in %v", left)
	}
	if want := []string{store.CredentialCreated, store.CredentialRevoked, store.CredentialCreated, store.CredentialExpiring}; !slices.Equal(types(r.Events[3:]), want) {
		t.Errorf("events = %v, want %v", types(r.Events[3:]), want)
	}
	var data struct {
		CredentialID  string `json:"credential_id"`
		Before, After struct {
			ExpiresAt *time.Time `json:"expires_at"`
		}
	}
	if err := json.Unmarshal(r.Events[6].Data, &data); err != nil || data.CredentialID != r.Credentials[1].ID || r.Events[6].ActorID != db.AdminName ||
		data.Before.ExpiresAt != nil || data.After.ExpiresAt == nil || !data.After.ExpiresAt.Equal(*r.Credentials[1].ExpiresAt) {
		t.Errorf("event = %s, %v", r.Events[6].Data, err)
	}

	// A later rotation does not give time back.
	fourth := rotate(t, admin, "alice", 2*time.Hour)
	if after := inspect(t, admin, "alice"); !after.Credentials[1].ExpiresAt.Equal(*r.Credentials[1].ExpiresAt) {
		t.Errorf("the end moved to %v", after.Credentials[1].ExpiresAt)
	}
	storetest.Exec(t, db.URL, "UPDATE credential SET expires_at = now() WHERE id = '"+r.Credentials[1].ID+"'")
	if accepted(t, server, second) != nil || accepted(t, server, third) == nil {
		t.Error("only the token whose overlap is over must be refused")
	}
	for _, overlap := range []time.Duration{-time.Second, store.MaxOverlap + time.Second} {
		if _, err := store.RotateToken(t.Context(), admin, "alice", overlap); err == nil {
			t.Errorf("an overlap of %v was accepted", overlap)
		}
	}

	if err := store.RevokeToken(t.Context(), admin, "alice", r.Credentials[2].ID); err != nil {
		t.Fatal(err)
	}
	if accepted(t, server, third) != nil || accepted(t, server, fourth) == nil {
		t.Error("only the credential that was withdrawn must be refused")
	}
	bob, _ := create(t, admin, "bob")
	for _, id := range []string{r.Credentials[0].ID, r.Credentials[1].ID, inspect(t, admin, bob.ID).Credentials[0].ID} {
		if err := store.RevokeToken(t.Context(), admin, "alice", id); err == nil {
			t.Errorf("%s was revoked: it has ended, or is another agent's", id)
		}
	}
}

func TestAgentStates(t *testing.T) {
	_, admin, server := registry(t)
	a, token := create(t, admin, "alice")
	setStatus(t, admin, "alice", store.Suspended)
	if got := accepted(t, server, token); got == nil || got.Status != store.Suspended {
		t.Errorf("suspended: %+v", got)
	}
	if err := store.SetAgentStatus(t.Context(), admin, "alice", store.Suspended); err == nil {
		t.Error("suspended twice")
	}
	setStatus(t, admin, "alice", store.Active)
	if got := accepted(t, server, token); got == nil || got.Status != store.Active {
		t.Errorf("reactivated: %+v", got)
	}
	second := rotate(t, admin, "alice", time.Hour)
	setStatus(t, admin, "alice", store.Revoked)
	if accepted(t, server, token) != nil || accepted(t, server, second) != nil {
		t.Error("a token of a revoked agent works")
	}

	before := everything(t, admin)
	_, updated := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Owner: text("x")})
	_, rotated := store.RotateToken(t.Context(), admin, "alice", 0)
	for _, err := range []error{updated, rotated,
		store.SetAgentStatus(t.Context(), admin, "alice", store.Active),
		store.SetAgentStatus(t.Context(), admin, "alice", store.Revoked),
	} {
		if err == nil || !strings.Contains(err.Error(), "revoked, which is final") {
			t.Errorf("error = %v", err)
		}
	}
	if everything(t, admin) != before {
		t.Error("a refused act left something")
	}

	r := inspect(t, admin, a.ID)
	want := []string{
		store.AgentCreated, store.PolicyChanged, store.CredentialCreated, store.AgentSuspended, store.AgentReactivated,
		store.CredentialCreated, store.CredentialExpiring, store.AgentRevoked, store.CredentialRevoked, store.CredentialRevoked,
	}
	if !slices.Equal(types(r.Events), want) || len(r.Credentials) != 2 || r.Owner != "Team A" {
		t.Errorf("what is kept of a revoked agent: %+v", r)
	}
	if n := value(t, admin, "SELECT count(*)::text FROM event WHERE data IS NULL"); n != "3" {
		t.Errorf("%s events without data, want the 3 changes of state", n)
	}
	if e := r.Events[3]; e.PreviousState == nil || *e.PreviousState != "active" || e.NewState == nil || *e.NewState != "suspended" {
		t.Errorf("event = %+v", e)
	}
}

// An agent recovered from Git has neither profile nor policy, and there can be several.
func TestAgentRecovered(t *testing.T) {
	db, admin, server := registry(t)
	storetest.Exec(t, db.URL, `INSERT INTO agent (id, name, owner, description, status)
		VALUES ('agt-1', 'one', 'unknown', '', 'suspended'), ('agt-2', 'two', 'unknown', '', 'suspended'), ('agt-3', 'three', 'unknown', '', 'suspended')`)
	missing := func(id string) string {
		return value(t, admin, "SELECT concat(profile IS NULL, policy_version IS NULL) FROM agent WHERE id = $1", id)
	}
	for _, name := range []string{"one", "two"} {
		update(t, admin, name, store.AgentChanges{Name: text(name + "-b"), Owner: text("Team A")})
	}
	setStatus(t, admin, "one-b", store.Revoked)
	setStatus(t, admin, "three", store.Revoked)
	for _, id := range []string{"agt-1", "agt-2", "agt-3"} {
		if got := missing(id); got != "tt" {
			t.Errorf("%s: profile and policy missing: %s, want tt", id, got)
		}
	}
	reactivate := func(want string) {
		t.Helper()
		if err := store.SetAgentStatus(t.Context(), admin, "two-b", store.Active); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("reactivated without a profile or a policy: %v", err)
		}
	}
	reactivate("needs a profile and a policy")
	update(t, admin, "two-b", store.AgentChanges{Policy: cpu(500)})
	reactivate("needs a profile and a policy")
	if _, err := store.UpdateAgent(t.Context(), admin, "two-b", store.AgentChanges{Profile: text("")}); err == nil {
		t.Error("an empty profile was accepted")
	}
	update(t, admin, "two-b", store.AgentChanges{Profile: text("https://two.example/")})
	setStatus(t, admin, "two-b", store.Active)
	token := rotate(t, admin, "two-b", 0)
	if a := accepted(t, server, token); a == nil || a.ID != "agt-2" || a.PolicyVersion != 1 || a.Profile != "https://two.example/" {
		t.Errorf("authenticated = %+v", a)
	}
}

// Two administrators change the policy at once, many times: no change is lost, and each event
// starts from the result of the one before.
func TestAdministratorsAtOnce(t *testing.T) {
	db, admin, _ := registry(t)
	create(t, admin, "alice")
	password, _ := db.URL.User.Password()
	second := db.AdminName + "2"
	storetest.Exec(t, db.URL, "CREATE ROLE "+second+" LOGIN PASSWORD '"+password+"' IN ROLE a2p_admin")
	t.Cleanup(func() { storetest.Exec(t, db.URL, "DROP ROLE "+second) })
	const each = 10
	var both sync.WaitGroup
	for i, pool := range []*pgxpool.Pool{admin, openAdmin(t, db.File(t, second, password))} {
		both.Go(func() {
			for n := range each {
				if _, err := store.UpdateAgent(t.Context(), pool, "alice", store.AgentChanges{Policy: cpu(1001 + 2*n + i)}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	both.Wait()
	r := inspect(t, admin, "alice")
	if r.PolicyVersion != 1+2*each || len(r.Policies) != 1+2*each {
		t.Errorf("version %d of %d, want %d", r.PolicyVersion, len(r.Policies), 1+2*each)
	}
	by := map[string]int{}
	var last json.RawMessage
	for _, e := range r.Events {
		if e.Type != store.PolicyChanged {
			continue
		}
		var data struct{ Before, After json.RawMessage }
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		if last != nil && string(data.Before) != string(last) {
			t.Errorf("event %d starts from %s, want %s", e.ID, data.Before, last)
		}
		last = data.After
		by[e.RecordedBy]++
	}
	if by[db.AdminName] != 1+each || by[second] != each {
		t.Errorf("recorded by %v", by)
	}
}

func TestImport(t *testing.T) {
	db, admin, server := registry(t)
	former := func(name, token string) store.FormerAgent {
		return store.FormerAgent{Name: name, Profile: "https://" + name + ".example/", TokenSHA256: sha256.Sum256([]byte(token)), Policy: cpu(700)}
	}
	two := []store.FormerAgent{former("alice", "former-a"), former("bob", "former-b")}
	for _, bad := range []store.FormerAgent{former("carol", "former-a"), former("alice", "former-c"), former("agt-c", "former-c")} {
		if _, err := store.ImportAgents(t.Context(), admin, append(slices.Clone(two), bad)); err == nil {
			t.Errorf("%s was imported", bad.Name)
		}
	}
	if agents, err := store.Agents(t.Context(), admin); err != nil || len(agents) != 0 {
		t.Errorf("a refused import left %v, %v", agents, err)
	}

	if added, err := store.ImportAgents(t.Context(), admin, two); err != nil || !slices.Equal(added, []string{"alice", "bob"}) {
		t.Fatalf("added %v, %v", added, err)
	}
	for _, token := range []string{"former-a", "former-b"} {
		if got := accepted(t, server, token); got == nil || got.Owner != "imported" || got.Policy.Kinds["namespace"].Max["cpu_millicores"] != 700 {
			t.Errorf("%s: %+v", token, got)
		}
	}
	if r := inspect(t, admin, "alice"); r.Events[0].Type != store.AgentImported || r.Events[0].ActorID != db.AdminName {
		t.Errorf("event = %+v", r.Events[0])
	}

	// What was done since stays: the token of alice was replaced and her name is another.
	rotate(t, admin, "alice", 0)
	update(t, admin, "alice", store.AgentChanges{Name: text("alicia")})
	before := everything(t, admin)
	if added, err := store.ImportAgents(t.Context(), admin, two); err != nil || len(added) != 0 {
		t.Errorf("again: added %v, %v", added, err)
	}
	if after := everything(t, admin); after != before {
		t.Errorf("the second import changed something:\n%s\nbefore:\n%s", after, before)
	}
}

func TestEventsAppendOnly(t *testing.T) {
	db, admin, server := registry(t)
	a, _ := create(t, admin, "alice")
	before := everything(t, admin)
	for name, pool := range map[string]*pgxpool.Pool{"server": server, "administrator": admin} {
		for _, sql := range []string{
			"UPDATE event SET type = 'x'", "UPDATE event SET type = 'x' WHERE false", "DELETE FROM event", "TRUNCATE event", "TRUNCATE agent CASCADE",
		} {
			refused(t, name, pool, sql)
		}
	}
	const columns = "INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source, agent_id) VALUES "
	refused(t, "server", server, columns+"('agent.revoked', 'administration', 'administrator', '"+db.AdminName+"', '"+db.AdminName+"', 'a2p', '"+a.ID+"')")
	// Nor an act under another name, nor the ids of the events to come, without which no act could be recorded.
	if _, err := server.Exec(t.Context(), columns+"('agent.revoked', 'lifecycle', 'agent', '"+a.ID+"', 'x', 'a2p', '"+a.ID+"')"); err == nil {
		t.Error("the server recorded a revocation under another category")
	}
	refused(t, "server", server, columns+"('request.accepted', 'intent', 'administrator', '"+db.AdminName+"', 'x', 'a2p', '"+a.ID+"')")
	for column, value := range map[string]string{"id": "1000", "at": "'2001-01-01'"} {
		refused(t, "server", server, "INSERT INTO event ("+column+", type, category, actor_type, actor_id, recorded_by, source) OVERRIDING SYSTEM VALUE VALUES ("+
			value+", 'request.accepted', 'intent', 'agent', '"+a.ID+"', 'x', 'a2p')")
	}
	if after := everything(t, admin); after != before {
		t.Errorf("events changed:\n%s\nbefore:\n%s", after, before)
	}
	if _, err := server.Exec(t.Context(), columns+"('request.accepted', 'intent', 'agent', '"+a.ID+"', '"+db.AdminName+"', 'a2p', '"+a.ID+"')"); err != nil {
		t.Fatal(err)
	}
	if by := value(t, admin, "SELECT recorded_by FROM event WHERE category = 'intent'"); by != "a2p_server" {
		t.Errorf("recorded by %s", by)
	}
}

func refused(t *testing.T, who string, pool *pgxpool.Pool, sql string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), sql)
	if refused, ok := errors.AsType[*pgconn.PgError](err); !ok || refused.Code != "42501" {
		t.Errorf("%s: %s: %v, want insufficient_privilege", who, sql, err)
	}
}

func TestServerCannotManageAgents(t *testing.T) {
	_, admin, server := registry(t)
	a, token := create(t, admin, "alice")
	for _, sql := range []string{
		"INSERT INTO agent (id, name, owner, description, status) VALUES ('agt-x', 'x', 'x', '', 'suspended')",
		"UPDATE agent SET status = 'active'", "UPDATE agent SET policy_version = 1", "UPDATE agent SET name = 'x'",
		"INSERT INTO credential (id, agent_id, digest) VALUES ('crd-x', '" + a.ID + "', sha256('x'))",
		"UPDATE credential SET expires_at = NULL", "UPDATE credential SET revoked_at = NULL",
		"UPDATE credential SET digest = sha256('x')", "UPDATE credential SET agent_id = '" + a.ID + "'",
		"INSERT INTO policy (agent_id, version, document) VALUES ('" + a.ID + "', 2, '{}')",
		"UPDATE policy SET document = '{}'",
		"INSERT INTO schema_migration (version, name, sha256) VALUES (99, 'x', 'x')",
		"ALTER TABLE event DISABLE TRIGGER ALL", "DROP FUNCTION event_recorded CASCADE",
	} {
		refused(t, "server", server, sql)
	}
	// The functions of the store meet the same refusal.
	if _, _, err := store.CreateAgent(t.Context(), server, draft("bob")); err == nil {
		t.Error("the server created an agent")
	}
	if err := store.SetAgentStatus(t.Context(), server, "alice", store.Suspended); err == nil {
		t.Error("the server suspended an agent")
	}
	if accepted(t, server, token) == nil {
		t.Error("the agent changed")
	}
}

// Whatever the server's role holds a lock on, an administrator can revoke.
func TestServerCannotDelayRevocation(t *testing.T) {
	_, admin, server := registry(t)
	create(t, admin, "alice")
	for _, table := range []string{"agent", "credential", "policy", "event"} {
		refused(t, "server", server, "SELECT FROM "+table+" FOR KEY SHARE")
		refused(t, "server", server, "DO $$ BEGIN LOCK TABLE "+table+" IN ROW EXCLUSIVE MODE; END $$")
	}
	tx, err := server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if tag, err := tx.Exec(t.Context(), "SELECT FROM credential_use FOR UPDATE"); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("%v, %v", tag, err)
	}
	if err := store.SetAgentStatus(t.Context(), admin, "alice", store.Revoked); err != nil {
		t.Error(err)
	}
}

// Whoever holds the server's credential writes when a token was used, and events. Neither may
// stop an administrator, nor pass for another's act.
func TestServerCannotStopAdministrators(t *testing.T) {
	_, admin, server := registry(t)
	a, _ := create(t, admin, "alice")
	for _, at := range []string{"infinity", "-infinity", "294000-01-01"} {
		if _, err := server.Exec(t.Context(), "UPDATE credential_use SET last_used_at = $1::text::timestamptz", at); err != nil {
			t.Fatal(err)
		}
		if used := inspect(t, admin, "alice").Credentials[0].LastUsedAt; used == nil || time.Since(*used).Abs() > 2*time.Minute {
			t.Errorf("%s: used at %v", at, used)
		}
	}
	const add = "INSERT INTO event (type, category, actor_type, actor_id, source, agent_id) VALUES ($1, 'intent', $2, 'operator', 'a2p', $3)"
	for _, forged := range [][2]string{
		{"agent.revoked ", "agent"}, {"x.y\n4\tadministrator operator\tagent.suspended", "agent"}, {"\u202ex.y", "agent"},
		{"request.accepted", "administrator "}, {"request.accepted", "agent\n"}, {"request.accepted", "Administrator"},
	} {
		if _, err := server.Exec(t.Context(), add, forged[0], forged[1], a.ID); err == nil {
			t.Errorf("%q by %q was recorded", forged[0], forged[1])
		}
	}
	tx, err := server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), add, "request.accepted", "agent", a.ID); err != nil {
		t.Fatal(err)
	}
	profile := "https://new.example/profile.json"
	if _, err := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Name: new("alicia"), Profile: &profile}); err != nil {
		t.Errorf("a new name and profile while the server adds an event: %v", err)
	}
	if err := store.SetAgentStatus(t.Context(), admin, "alicia", store.Revoked); err != nil {
		t.Error(err)
	}
}

// An act and its event are one: when the event cannot be written, the act does not happen.
func TestActWithoutEvent(t *testing.T) {
	db, admin, _ := registry(t)
	create(t, admin, "alice")
	before := everything(t, admin)
	storetest.Exec(t, db.URL, "ALTER TABLE event ADD CONSTRAINT full_disk CHECK (false) NOT VALID")
	_, _, created := store.CreateAgent(t.Context(), admin, draft("bob"))
	_, updated := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Owner: text("x")})
	_, limited := store.UpdateAgent(t.Context(), admin, "alice", store.AgentChanges{Policy: cpu(500)})
	_, rotated := store.RotateToken(t.Context(), admin, "alice", 0)
	credential := inspect(t, admin, "alice").Credentials[0].ID
	for i, err := range []error{created, updated, limited, rotated,
		store.RevokeToken(t.Context(), admin, "alice", credential),
		store.SetAgentStatus(t.Context(), admin, "alice", store.Suspended),
		store.SetAgentStatus(t.Context(), admin, "alice", store.Revoked),
	} {
		if err == nil || !strings.Contains(err.Error(), "full_disk") {
			t.Errorf("act %d: %v", i, err)
		}
	}
	if after := everything(t, admin); after != before {
		t.Errorf("an act without its event:\n%s\nbefore:\n%s", after, before)
	}
}
