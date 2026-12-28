package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

// A Capacity is created, degraded, changed, drifted and released, its agent renamed and revoked, and
// another agent gets the name. The commands have no address of GitLab, which can be gone.
func TestCapacityCommands(t *testing.T) {
	db := storetest.New(t)
	// ok runs a command that must succeed.
	ok := func(args ...string) string {
		t.Helper()
		code, stdout, stderr := a2p(t, db.AdminFile, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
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
	fails("a2p database migrate", "capacity", "list")
	fails("a2p database migrate", "audit")
	ok("database", "migrate")
	for _, name := range []string{"alice", "bob"} {
		ok("agent", "create", "--name", name, "--owner", "Team "+name, "--profile", "https://"+name+".example/", "--policy", write(t, limited))
	}
	server, err := store.Open(t.Context(), db.ServerFile, sources)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	agents := map[string]*store.Agent{}
	read := func() {
		t.Helper()
		all, err := store.Agents(t.Context(), server)
		if err != nil {
			t.Fatal(err)
		}
		for i := range all {
			agents[all[i].Owner] = &all[i]
		}
	}
	read()

	small, bigger := capacity.Parameters{"pods": 5}, capacity.Parameters{"pods": 9}
	n := 0
	ask := func(owner, action string, parameters, previous capacity.Parameters) *store.Request {
		t.Helper()
		n++
		seen, err := store.LatestRequest(t.Context(), server, "namespace", "team-a")
		if err != nil {
			t.Fatal(err)
		}
		r, _, err := store.Accept(t.Context(), server, store.Acceptance{
			Agent: agents[owner], Kind: "namespace", Name: "team-a", Action: action, Parameters: parameters, Previous: previous,
			Keys: [][]byte{[]byte(fmt.Sprintf("%032d", n))}, Fingerprint: make([]byte, 32), CorrelationID: fmt.Sprint("ticket-", n), ProjectID: 7, Seen: seen, NameIsFree: true, Module: "terraform", Format: 1, Placement: capacity.Placement{Name: "local", Provider: "kubernetes"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	day := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	merge := func(r *store.Request) {
		t.Helper()
		at := day.Add(time.Duration(n) * time.Hour)
		if _, err := store.RecordDelivery(t.Context(), server, r, store.MergeRequest{
			Branch: r.Branch, Number: 10 + n, URL: fmt.Sprint("https://gitlab.example/", 10+n), SubmittedAt: at, State: capacity.Merged, UpdatedAt: at,
			DecidedAt: at, DecidedBy: "jane", MergedSHA: fmt.Sprint("sha-", n),
		}); err != nil {
			t.Fatal(err)
		}
	}
	began := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	observe := func(phase, reason string) {
		t.Helper()
		storetest.Exec(t, db.URL, "UPDATE capacity SET next_observation_at = now() WHERE ended_at IS NULL")
		o, err := store.LeaseObservation(t.Context(), server, ways(t))
		if err != nil || o == nil {
			t.Fatal(o, err)
		}
		latest := o.LatestMerged()
		if err := store.RecordObservation(t.Context(), server, o, &store.Sight{Phase: phase, Reason: reason, PipelineID: 20 + n, Run: store.Run{RunID: fmt.Sprint(20 + n), RunURL: "https://gitlab.example/p", RunRevision: "sha-of-main", RunBeganAt: &began}, Observation: store.Observation{
			OnMain: latest.Action != capacity.Release, Parameters: latest.Parameters,
			Conditions: []capacity.Condition{{Type: "Accepted", Source: "gitlab"}, {Type: "Applied", Source: "gitlab"}, {Type: "Available", Source: "kubernetes"}}, Resources: []capacity.Resource{},
		}}); err != nil {
			t.Fatal(err)
		}
	}

	creation := ask("Team alice", capacity.Create, small, nil)
	fails("GitLab was not asked", "capacity", "release", "namespace.team-a") // it is open
	merge(creation)
	observe(capacity.Ready, "observed")
	observe(capacity.Degraded, "provider_error")
	ok("agent", "update", "alice", "--policy", write(t, `{"kinds": {"namespace": {"max": {"pods": 9}}}}`))
	read()
	merge(ask("Team alice", capacity.Change, bigger, small))
	observe(capacity.Ready, "observed")
	observe(capacity.Drifted, "differs_from_main")
	ok("agent", "update", "alice", "--name", "carol")
	ok("agent", "revoke", "carol")

	out := ok("capacity", "list")
	for _, want := range []string{"namespace.team-a", "carol", "drifted", "differs_from_main", "s ago", "-"} {
		if !strings.Contains(out, want) {
			t.Errorf("list has no %q:\n%s", want, out)
		}
	}
	for _, id := range []string{"namespace.team-b", "invented.team-a", "namespace.", ""} {
		fails("", "capacity", "release", id)
		fails("there never was a Capacity", "capacity", "show", id)
	}
	out = ok("capacity", "release", "namespace.team-a")
	request := strings.TrimSuffix(strings.Fields(out)[1], ",")
	fails(request, "capacity", "release", "namespace.team-a")
	if out := ok("capacity", "list", "--json"); !strings.Contains(out, `"open_request":"`+request+`"`) || strings.Count(out, "\n") != 1 {
		t.Errorf("list --json = %s", out)
	}
	release, err := store.Lease(t.Context(), server, 7, "", ways(t))
	if err != nil || release == nil || release.ID != request {
		t.Fatal(release, err)
	}
	n++
	merge(release)
	observe(capacity.Releasing, "resources_left")
	observe(capacity.Released, "resources_gone")
	ask("Team bob", capacity.Create, small, nil)

	// The eleven questions, from the output alone.
	show := func() (all []store.CapacityRecord) {
		t.Helper()
		for line := range strings.Lines(ok("capacity", "show", "namespace.team-a", "--json")) {
			var c store.CapacityRecord
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				t.Fatal(err)
			}
			all = append(all, c)
		}
		return all
	}
	all := show()
	if len(all) != 2 || len(all[0].Requests) != 3 || len(all[1].Requests) != 1 || all[1].Agent != "bob" || all[1].EndedAt != nil {
		t.Fatalf("show = %+v", all)
	}
	for _, c := range all {
		if !slices.IsSortedFunc(c.Events, func(a, b store.Event) int { return cmp.Compare(a.ID, b.ID) }) {
			t.Errorf("the events of %s are not in their order", c.UID)
		}
	}
	c := all[0]
	first, second, third := c.Requests[0], c.Requests[1], c.Requests[2]
	reached := func(phase string) (at []time.Time) {
		for _, e := range c.Events {
			if e.Type == store.CapacityPhaseChanged && *e.NewState == phase {
				at = append(at, e.At)
			}
		}
		return at
	}
	alice := agents["Team alice"].ID
	for question, right := range map[string]bool{
		"who requested it":            first.ActorType == "agent" && first.ActorID == alice && c.AgentID == alice && c.Agent == "carol" && c.AgentStatus == store.Revoked,
		"who answers for the agent":   c.AgentOwner == "Team alice",
		"what was asked at first":     first.Action == capacity.Create && first.Parameters["pods"] == 5 && first.CorrelationID == "ticket-1",
		"what was asked after":        second.Action == capacity.Change && second.Parameters["pods"] == 9 && second.PreviousParameters["pods"] == 5,
		"which policy allowed it":     first.PolicyVersion == 1 && first.Policy.Kinds["namespace"].Max["cpu_millicores"] == 1000 && second.PolicyVersion == 2 && second.Policy.Kinds["namespace"].Max["pods"] == 9,
		"which merge request, commit": first.MergeRequest == 11 && first.MergeRequestURL == "https://gitlab.example/11" && first.MergedSHA == "sha-1" && second.MergeRequest == 12,
		"who decided":                 first.DecidedBy == "jane" && first.DecidedAt.Equal(day.Add(time.Hour)) && third.DecidedBy == "jane",
		"which pipeline":              first.PipelineID == 21 && first.PipelineURL != "" && second.PipelineID == 22,
		"which execution": first.RunID == "21" && first.RunURL == "https://gitlab.example/p" && first.RunRevision == "sha-of-main" && first.RunBeganAt.Equal(began) &&
			first.RunEndedAt == nil && second.RunID == "22",
		"how it is made":      c.Module == "terraform" && c.Format == 1 && c.Placement == "local",
		"when it was ready":   len(reached(capacity.Ready)) == 2,
		"degraded or drifted": len(reached(capacity.Degraded)) == 1 && len(reached(capacity.Drifted)) == 1,
		"who released it": third.Action == capacity.Release && third.ActorType == "administrator" && third.ActorID == db.AdminName && third.ID == request &&
			third.Policy == nil && third.PreviousParameters["pods"] == 9,
		"whether the removal succeeded": third.Status == store.Succeeded && c.Phase == capacity.Released && c.EndedAt != nil,
	} {
		if !right {
			t.Errorf("%s: not in %+v", question, c.Requests)
		}
	}
	out = ok("capacity", "show", "namespace.team-a")
	for _, want := range []string{"Team alice", "administrator " + db.AdminName, `{"pods":9}`, "jane", "sha-3", "resources_gone", "request.accepted", all[1].UID, "terraform, format 1\n", "placement  local", "sha-of-main", "https://gitlab.example/p"} {
		if !strings.Contains(out, want) {
			t.Errorf("show has no %q:\n%s", want, out)
		}
	}
	for args, want := range map[string]int{"": 1, "--all": 2, "--all --agent carol": 1, "--agent carol": 0, "--agent " + alice + " --all": 1, "--agent nobody --all": 0} {
		if got := strings.Count(ok(append([]string{"capacity", "list", "--json"}, strings.Fields(args)...)...), "\n"); got != want {
			t.Errorf("list %s: %d, want %d", args, got, want)
		}
	}

	events := func(args ...string) (all []store.Event) {
		t.Helper()
		for line := range strings.Lines(ok(append([]string{"audit", "--json"}, args...)...)) {
			var e store.Event
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			all = append(all, e)
		}
		if !slices.IsSortedFunc(all, func(a, b store.Event) int { return int(a.ID - b.ID) }) {
			t.Errorf("%v: not in their order", args)
		}
		return all
	}
	every := events()
	pick := func(wanted func(store.Event) bool) (all []store.Event) {
		for _, e := range every {
			if wanted(e) {
				all = append(all, e)
			}
		}
		return all
	}
	middle := every[len(every)/2].At
	of := func(c store.CapacityRecord) func(store.Event) bool {
		return func(e store.Event) bool { return e.CapacityUID != nil && *e.CapacityUID == c.UID }
	}
	for args, want := range map[string][]store.Event{
		"--agent carol":                               pick(func(e store.Event) bool { return e.AgentID != nil && *e.AgentID == alice }),
		"--agent " + alice:                            pick(func(e store.Event) bool { return e.AgentID != nil && *e.AgentID == alice }),
		"--agent alice":                               nil,
		"--capacity namespace.team-a":                 pick(func(e store.Event) bool { return of(all[0])(e) || of(all[1])(e) }),
		"--capacity namespace.team-b":                 nil,
		"--request " + request:                        pick(func(e store.Event) bool { return e.RequestID != nil && *e.RequestID == request }),
		"--type policy.changed":                       pick(func(e store.Event) bool { return e.Type == store.PolicyChanged }),
		"--since " + middle.Format(time.RFC3339Nano):  pick(func(e store.Event) bool { return !e.At.Before(middle) }),
		"--limit 3":                                   every[len(every)-3:],
		"--agent carol --type capacity.phase_changed": pick(func(e store.Event) bool { return e.Type == store.CapacityPhaseChanged && of(all[0])(e) }),
	} {
		got := events(strings.Fields(args)...)
		if a, b := fmt.Sprintf("%d", ids(got)), fmt.Sprintf("%d", ids(want)); a != b {
			t.Errorf("audit %s: %s, want %s", args, a, b)
		}
	}
	// What an administrator did, and in whose name.
	did := ""
	for _, e := range events("--agent", "carol") {
		if e.ActorType == "administrator" {
			did += e.Type + " "
			if e.ActorID != db.AdminName || e.RecordedBy != db.AdminName {
				t.Errorf("event %+v", e)
			}
		}
	}
	if did != "agent.created policy.changed credential.created policy.changed agent.updated agent.revoked credential.revoked request.accepted " {
		t.Errorf("the administrator did %s", did)
	}
	if out := ok("audit", "--type", "agent.revoked"); !strings.Contains(out, "agent.revoked") || strings.Count(out, "\n") != 2 {
		t.Errorf("audit = %s", out)
	}
	// 100 unless told otherwise.
	storetest.Exec(t, db.URL, "INSERT INTO event (type, category, actor_type, actor_id, source, capacity_uid) SELECT 'capacity.observed', 'provider_observation', 'server', 'x', E'a\\nb', '"+all[1].UID+"' FROM generate_series(1, 200)")
	if got := len(events()); got != 100 {
		t.Errorf("%d events", got)
	}

	// The server's role wrote these texts.
	storetest.Exec(t, db.URL, `UPDATE request SET reason = E'x\033[2K', decided_by = E'y\nz' WHERE id = '`+request+`'; UPDATE capacity SET name = E'x\n\033[2K' WHERE ended_at IS NULL`)
	for _, args := range [][]string{{"capacity", "list"}, {"capacity", "show", "namespace.team-a"}, {"audit"}} {
		if out := ok(args...); strings.Contains(out, "\033") || strings.Contains(out, "\nz") {
			t.Errorf("%v commands the terminal: %q", args, out)
		}
	}
}

func ids(events []store.Event) []int64 {
	all := []int64{}
	for _, e := range events {
		all = append(all, e.ID)
	}
	return all
}

// a2p capacity release of what an attachment names exits with 1, names the attachment, and
// records nothing; once the attachment never was, the release is recorded.
func TestCapacityReleaseInUse(t *testing.T) {
	db := storetest.New(t)
	for _, args := range [][]string{
		{"database", "migrate"},
		{"agent", "create", "--name", "alice", "--owner", "Team A", "--profile", "https://alice.example/",
			"--policy", write(t, `{"kinds": {"namespace": {}, "redis": {}, "attachment": {}}}`)},
	} {
		if code, _, stderr := a2p(t, db.AdminFile, args...); code != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
		}
	}
	server, err := store.Open(t.Context(), db.ServerFile, sources)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	agents, err := store.Agents(t.Context(), server)
	if err != nil || len(agents) != 1 {
		t.Fatal(agents, err)
	}
	n := 0
	uids := map[string]string{}
	accept := func(kind, name string, p capacity.Parameters, state capacity.ChangeState) {
		t.Helper()
		n++
		r, _, err := store.Accept(t.Context(), server, store.Acceptance{
			Agent: &agents[0], Kind: kind, Name: name, Action: capacity.Create, Parameters: p,
			Keys: [][]byte{[]byte(fmt.Sprintf("%032d", n))}, Fingerprint: make([]byte, 32), ProjectID: 7, NameIsFree: true, Module: "terraform", Format: 1, Placement: capacity.Placement{Name: "local", Provider: "kubernetes"},
			Named: map[string]string{"service": uids["redis"], "namespace": uids["namespace"]},
		})
		if err != nil {
			t.Fatal(err)
		}
		uids[kind] = r.CapacityUID
		at := time.Date(2026, 12, 25, 10, n, 0, 0, time.UTC)
		for i, state := range []capacity.ChangeState{capacity.Open, state} { // submitted, then decided or not
			if _, err := store.RecordDecisions(t.Context(), server, 7, time.Time{}, store.MergeRequest{
				Branch: r.Branch, Number: n, URL: fmt.Sprint("https://gitlab.example/", n), SubmittedAt: at, State: state, UpdatedAt: at.Add(time.Duration(i) * time.Second),
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	accept("redis", "orders", capacity.Parameters{"plan": "small"}, capacity.Merged)
	accept("namespace", "team-a", capacity.Parameters{"pods": 5}, capacity.Merged)
	accept("attachment", "x", capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1}, capacity.Open)

	for _, id := range []string{"redis.orders", "namespace.team-a"} {
		before := rows(t, db)
		code, stdout, stderr := a2p(t, db.AdminFile, "capacity", "release", id)
		want := "a2p: " + id + " is in use: these attachments of its agent name it: attachment.x. Release them first. This is what the registry knows: GitLab was not asked\n"
		if code != 1 || stdout != "" || stderr != want {
			t.Errorf("release %s: exit %d, stdout %q, stderr %q", id, code, stdout, stderr)
		}
		for table, content := range rows(t, db) {
			if content != before[table] {
				t.Errorf("release %s: refused and changed %s", id, table)
			}
		}
	}
	// The owner closes the merge request of the attachment: it never was.
	var branch string
	if err := server.QueryRow(t.Context(), "SELECT branch FROM request WHERE branch LIKE 'a2p/attachment/%'").Scan(&branch); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordDecisions(t.Context(), server, 7, time.Time{}, store.MergeRequest{
		Branch: branch, Number: n, State: capacity.Closed, UpdatedAt: time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := a2p(t, db.AdminFile, "capacity", "release", "redis.orders"); code != 0 || !strings.Contains(stdout, "to release redis.orders") {
		t.Errorf("after the attachment: exit %d, %q, %q", code, stdout, stderr)
	}
}

func TestCapacityCommandsWithTheServersConnection(t *testing.T) {
	db := storetest.New(t)
	if code, _, stderr := a2p(t, db.AdminFile, "database", "migrate"); code != 0 {
		t.Fatal(stderr)
	}
	for _, args := range [][]string{{"capacity", "list"}, {"capacity", "show", "namespace.team-a"}, {"capacity", "release", "namespace.team-a"}, {"audit"}} {
		code, stdout, stderr := a2p(t, db.ServerFile, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "a2p_server is not an administrator") {
			t.Errorf("%v: exit %d, %q, %q", args, code, stdout, stderr)
		}
	}
}
