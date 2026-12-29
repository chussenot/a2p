package capacity

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func raw(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"team-a": true, "a": true, "a1": true, "a" + strings.Repeat("b", 39): true,
		"": false, "Team_A": false, "-a": false, "a-": false, "1a": false, "a.b": false, "a/b": false, "a\n": false,
		"a" + strings.Repeat("b", 40): false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v", name, got)
		}
	}
}

func TestIdentity(t *testing.T) {
	k, name := ParseID("namespace.team-a")
	if k == nil || name != "team-a" || k.ResourceName(name) != "a2p-ns-team-a" {
		t.Errorf("namespace.team-a: %v, %q", k, name)
	}
	for _, id := range []string{"", "namespace", "namespace.", "other.team-a", "namespace.a.b", "namespace.../x"} {
		if k, _ := ParseID(id); k != nil {
			t.Errorf("ParseID(%q) found a kind", id)
		}
	}
	prefixes := map[string]bool{}
	for _, k := range Kinds() {
		if prefixes[k.Prefix] {
			t.Errorf("two kinds have the prefix %s", k.Prefix)
		}
		prefixes[k.Prefix] = true
	}
}

func TestCheckNamespace(t *testing.T) {
	const good = `{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}`
	p, problems := namespace.Check("", raw(t, good))
	if len(problems) > 0 || !reflect.DeepEqual(p, Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}) {
		t.Fatalf("%v, %v", p, problems)
	}
	for body, path := range map[string]string{
		`{"cpu_millicores": 99, "memory_mib": 512, "pods": 5}`:                     "$.parameters.cpu_millicores",
		`{"cpu_millicores": 4001, "memory_mib": 512, "pods": 5}`:                   "$.parameters.cpu_millicores",
		`{"cpu_millicores": 500, "memory_mib": 64, "pods": 5}`:                     "$.parameters.memory_mib",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": 0}`:                    "$.parameters.pods",
		`{"cpu_millicores": 500, "memory_mib": 512}`:                               "$.parameters.pods",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": 1.5}`:                  "$.parameters.pods",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": "5"}`:                  "$.parameters.pods",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": null}`:                 "$.parameters.pods",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": 5, "cpu": 1}`:          "$.parameters.cpu",
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": 5, "a b'": 1}`:         `$.parameters["a b'"]`,
		`{"cpu_millicores": 500, "memory_mib": 512, "pods": 99999999999999999999}`: "$.parameters.pods",
	} {
		p, problems := namespace.Check("", raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != path {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	if got := namespace.OverLimit(p, map[string]int{"cpu_millicores": 499, "pods": 5}); len(got) != 1 || got[0].Path != "$.parameters.cpu_millicores" || !strings.Contains(got[0].Content, "499") {
		t.Errorf("over the limit: %v", got)
	}
}

// Text reaches a merge request, where GitLab acts on some characters.
func TestCheckText(t *testing.T) {
	k := &Kind{Name: "text", Parameters: []Parameter{{Name: "description", Type: "string", Required: true, Minimum: 1, Maximum: 200}}}
	for value, ok := range map[string]bool{
		"Data (raw), it's 2nd-hand.": true, "Équipe données": true, strings.Repeat("é", 200): true,
		"": false, strings.Repeat("a", 201): false, "/merge": false, " a": false, "a\n/merge": false, "a `b`": false,
		"@root": false, "a @root": false, "a\r": false, "a\u2028b": false, "<b>": false, "a:b": false, "#1": false, "!1": false, "a\x00": false,
	} {
		quoted, _ := json.Marshal(value)
		if _, problems := k.Check("", map[string]json.RawMessage{"description": quoted}); (len(problems) == 0) != ok {
			t.Errorf("%q: %v", value, problems)
		}
	}
	if _, problems := k.Check("", raw(t, `{"description": 5}`)); len(problems) != 1 {
		t.Error("a number was accepted as text")
	}
}

func record() Record {
	return Record{
		Capacity: "namespace.team-a", Kind: "namespace", Name: "team-a", Action: Create, Agent: "alice",
		AgentID: "agt-" + strings.Repeat("a", 32), RequestID: "req-" + strings.Repeat("b", 32),
		Parameters:  Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5},
		Request:     RequestDigest("alice", "0123456789012345678901"),
		Fingerprint: Fingerprint("POST", "/v1/capacities", []byte(`{}`)),
	}
}

func TestRecord(t *testing.T) {
	release := record()
	release.Action, release.Parameters = Release, nil
	administrators := release
	administrators.Request, administrators.Fingerprint, administrators.Administrator = "", "", "jane"
	for _, r := range []Record{record(), release, administrators} {
		if got, ok := ParseCommitMessage(r.CommitMessage()); !ok || !reflect.DeepEqual(got, r) {
			t.Errorf("from the commit: %+v, %v", got, ok)
		}
		if got, ok := ParseDescription(r.Description("")); !ok || !reflect.DeepEqual(got, r) {
			t.Errorf("from the description: %+v, %v", got, ok)
		}
		if got, ok := ParseDescription(strings.ReplaceAll(r.Description(""), "\n", "\r\n")); !ok || got.Request != r.Request {
			t.Error("a description with CRLF is not read")
		}
		if strings.Contains(r.CommitMessage()+r.Description(""), "0123456789012345678901") {
			t.Error("the key is recorded")
		}
	}
	message := administrators.CommitMessage()
	if !strings.HasSuffix(message, "\nA2P-Administrator: jane\n") || strings.Contains(message, "A2P-Request:") || !IsCommitOf(message, release.RequestID) ||
		!strings.HasPrefix(administrators.Description(""), "Administrator `jane` asks to release the Capacity `namespace.team-a` of the agent `alice`") {
		t.Errorf("a release by an administrator: %s\n%s", message, administrators.Description(""))
	}
	for name, change := range map[string]func(*Record){
		"no id":              func(r *Record) { r.AgentID, r.RequestID = "", "" },
		"a digest":           func(r *Record) { r.Request = release.Request },
		"a fingerprint":      func(r *Record) { r.Fingerprint = release.Fingerprint },
		"another action":     func(r *Record) { r.Action, r.Parameters = Create, record().Parameters },
		"another line":       func(r *Record) { r.Administrator = "jane\nA2P-Agent: bob" },
		"no digest, by none": func(r *Record) { r.Administrator = "" },
	} {
		r := administrators
		change(&r)
		if _, ok := ParseCommitMessage(r.CommitMessage()); ok {
			t.Errorf("a record with %s is valid", name)
		}
	}
	placed := record()
	placed.Module, placed.Placement, placed.Format, placed.UID = "argocd", "local-b", 2, "cap-"+strings.Repeat("a", 32)
	if got, ok := ParseCommitMessage(placed.CommitMessage()); !ok || !reflect.DeepEqual(got, placed) {
		t.Errorf("of a placement: %+v, %v", got, ok)
	}
	for name, change := range map[string]func(*Record){
		"no digest":        func(r *Record) { r.Request = "zz" },
		"no fingerprint":   func(r *Record) { r.Fingerprint = "" },
		"an administrator": func(r *Record) { r.Administrator, r.Request, r.Fingerprint = "jane", "", "" },
		"half a way":       func(r *Record) { r.UID = "" },
	} {
		r := placed
		change(&r)
		if _, ok := ParseCommitMessage(r.CommitMessage()); ok {
			t.Errorf("a record of a placement with %s is valid", name)
		}
	}
	former := record()
	former.AgentID, former.RequestID = "", ""
	line := `{"capacity":"namespace.team-a","kind":"namespace","name":"team-a","action":"create","agent":"alice","parameters":{"cpu_millicores":500,"memory_mib":512,"pods":5},"request":"` +
		former.Request + `","fingerprint":"` + former.Fingerprint + `"}`
	if got, ok := ParseCommitMessage("chore\n\na2p-record: " + line + "\n\nA2P-Agent: alice\n"); !ok || !reflect.DeepEqual(got, former) {
		t.Errorf("from a commit of before the registry: %+v, %v", got, ok)
	}
	message = record().CommitMessage()
	for id, want := range map[string]bool{record().RequestID: true, "req-" + strings.Repeat("b", 31): false, "": false, record().AgentID: false} {
		if IsCommitOf(message, id) != want || IsCommitOf(strings.ReplaceAll(message, "\n", "\r\n"), id) != want {
			t.Errorf("the commit is of %q: %v", id, !want)
		}
	}
	other := former // whose key makes its id
	other.Request = strings.Repeat("e", 64)
	if record().ID() != record().RequestID || former.ID() != "req-"+former.Request[:32] || !IsCommitOf(former.CommitMessage(), former.ID()) ||
		IsCommitOf(former.CommitMessage(), other.ID()) || IsCommitOf(former.CommitMessage(), "") || IsCommitOf(message, former.ID()) {
		t.Errorf("the former request has the id %s", former.ID())
	}
	if !strings.Contains(release.Description(""), "Merging destroys the namespace") || strings.Contains(record().Description(""), "destroys") {
		t.Error("only a release says what it destroys")
	}
	if !strings.HasPrefix(record().CommitMessage(), "chore(capacity): create namespace team-a\n\n") {
		t.Errorf("subject: %q", record().CommitMessage())
	}
	if RequestDigest("alice", "k") == RequestDigest("bob", "k") || RequestDigest("a", "bk") == RequestDigest("ab", "k") {
		t.Error("two agents share a digest")
	}
	a := Fingerprint("POST", "/v1/capacities", []byte(`{"a":1}`))
	for _, b := range []string{Fingerprint("PUT", "/v1/capacities", []byte(`{"a":1}`)), Fingerprint("POST", "/v1/capacities/x", []byte(`{"a":1}`)), Fingerprint("POST", "/v1/capacities", []byte(`{"a": 1}`))} {
		if a == b {
			t.Error("two requests share a fingerprint")
		}
	}
}

func TestRecordThatIsNotOurs(t *testing.T) {
	edits := map[string]func(*Record){
		"kind":        func(r *Record) { r.Kind = "other" },
		"name":        func(r *Record) { r.Name = "team-b" },
		"id":          func(r *Record) { r.Capacity = "namespace.../../x" },
		"action":      func(r *Record) { r.Action = "merge" },
		"agent":       func(r *Record) { r.Agent = "alice\nA2P-Agent: bob" },
		"request":     func(r *Record) { r.Request = "x" },
		"agent id":    func(r *Record) { r.AgentID = "alice" },
		"request id":  func(r *Record) { r.RequestID = "" },
		"fingerprint": func(r *Record) { r.Fingerprint = strings.Repeat("A", 64) },
		"parameters":  func(r *Record) { r.Parameters = nil },
		"release":     func(r *Record) { r.Action = Release },
	}
	for name, edit := range edits {
		r := record()
		edit(&r)
		if _, ok := ParseDescription(r.Description("")); ok {
			t.Errorf("%s: accepted in a description", name)
		}
		if _, ok := ParseCommitMessage(r.CommitMessage()); ok {
			t.Errorf("%s: accepted in a commit", name)
		}
	}
	for _, s := range []string{"", "text", "\n```json\n", "\n```json\n{}\n```", "\n```json\n{\"more\": 1}\n```"} {
		if _, ok := ParseDescription(s); ok {
			t.Errorf("accepted %q", s)
		}
	}
}

func resources(states ...ResourceState) []Resource {
	var rs []Resource
	for _, s := range states {
		rs = append(rs, Resource{State: s, Health: Working})
	}
	return rs
}

func TestDecide(t *testing.T) {
	all := resources(Matching, Matching)
	some := resources(Matching, Absent)
	gone := resources(Absent, Absent)
	unread := resources(Matching, Unread)
	with := func(h Health, m string) []Resource {
		return []Resource{{State: Matching, Health: Working}, {State: Matching, Health: h, Message: m}}
	}
	on := func(e Execution, r []Resource) Facts {
		return Facts{OnMain: true, Action: Create, State: Merged, Execution: e, Resources: r}
	}
	off := func(e Execution, r []Resource) Facts {
		return Facts{Action: Release, State: Merged, Execution: e, Resources: r}
	}

	tests := []struct {
		name                         string // the row of the design's table, then the case
		facts                        Facts
		phase, reason                string
		accepted, applied, available string
	}{
		{"2 requested", Facts{Action: Create, State: Open}, Requested, "awaiting_merge", "False", "False", "False"},
		{"2 requested again after a release", Facts{Action: Create, State: Open, Execution: Executed, Resources: gone}, Requested, "awaiting_merge", "False", "False", "False"},
		{"3 rejected", Facts{Action: Create, State: Closed}, Rejected, "closed_without_merge", "False", "False", "False"},
		{"4 release, unread", off(Executed, unread), Unknown, "kubernetes_unavailable", "False", "True", "Unknown"},
		{"5 released", off(Executed, gone), Released, "resources_gone", "False", "True", "False"},
		{"5 removed by the owner's hand", Facts{Action: Create, State: Merged, Execution: Executed, Resources: gone}, Released, "resources_gone", "False", "True", "False"},
		{"6 creation still queued", off(Awaiting, gone), Releasing, "awaiting_execution", "False", "False", "False"},
		{"6 gone, execution failed", off(NotExecuted, gone), Releasing, "execution_failed", "False", "False", "False"},
		{"6 gone, execution not known", off(NotKnown, gone), Releasing, "execution_unknown", "False", "Unknown", "False"},
		{"7 release failed", off(NotExecuted, some), Failed, "release_failed", "False", "False", "False"},
		{"7 release canceled", off(Canceled, some), Failed, "release_failed", "False", "False", "False"},
		{"8 terminating", off(Executed, resources(Different, Absent)), Releasing, "awaiting_provider", "False", "True", "False"},
		{"9 release awaits", off(Awaiting, all), Releasing, "awaiting_execution", "False", "False", "False"},
		{"9 release runs", off(Executing, all), Releasing, "executing", "False", "False", "False"},
		{"9 release not known", off(NotKnown, all), Releasing, "execution_unknown", "False", "Unknown", "False"},
		{"10 unread", on(Executed, unread), Unknown, "kubernetes_unavailable", "True", "True", "Unknown"},
		{"11 ready", on(Executed, all), Ready, "observed", "True", "True", "True"},
		{"11 ready though another request failed", on(NotExecuted, all), Ready, "observed", "True", "False", "True"},
		{"11 ready, execution not known", on(NotKnown, all), Ready, "observed", "True", "Unknown", "True"},
		{"11 ready with an open release", Facts{OnMain: true, Action: Release, State: Open, Execution: Executed, Resources: all}, Ready, "observed", "True", "True", "True"},
		{"11 ready with a refused change", Facts{OnMain: true, Action: Change, State: Closed, Execution: Executed, Resources: all}, Ready, "observed", "True", "True", "True"},
		{"11 ready without any change", Facts{OnMain: true, Execution: Executed, Resources: all}, Ready, "observed", "True", "True", "True"},
		{"12 degraded", on(Executed, with(Broken, "refused")), Degraded, "provider_error", "True", "True", "False"},
		{"13 reconciling", on(Executed, with(Pending, "")), Reconciling, "awaiting_provider", "True", "True", "False"},
		{"14 awaiting", on(Awaiting, gone), Provisioning, "awaiting_execution", "True", "False", "False"},
		{"15 executing", on(Executing, some), Provisioning, "executing", "True", "False", "False"},
		{"16 partial", on(NotExecuted, some), Failed, "partially_applied", "True", "False", "False"},
		{"17 failed", on(NotExecuted, gone), Failed, "execution_failed", "True", "False", "False"},
		{"17 canceled with a match", on(Canceled, some), Failed, "execution_canceled", "True", "False", "False"},
		{"18 different", on(Executed, resources(Matching, Different)), Drifted, "differs_from_main", "True", "True", "False"},
		{"18 deleted by hand", on(Executed, gone), Drifted, "differs_from_main", "True", "True", "False"},
		{"19 not known", on(NotKnown, gone), Unknown, "execution_unknown", "True", "Unknown", "False"},
		{"no resource is not ready", on(Executed, nil), Drifted, "differs_from_main", "True", "True", "False"},
	}
	for _, tt := range tests {
		s, ok := Decide(tt.facts)
		if !ok || s.Phase != tt.phase || s.Reason != tt.reason {
			t.Errorf("%s: %s, %s", tt.name, s.Phase, s.Reason)
			continue
		}
		got := map[string]string{}
		for _, c := range s.Conditions {
			got[c.Type] = c.Status
			if c.Reason == "" {
				t.Errorf("%s: %s has no reason", tt.name, c.Type)
			}
		}
		if want := map[string]string{"Accepted": tt.accepted, "Applied": tt.applied, "Available": tt.available}; !maps.Equal(got, want) {
			t.Errorf("%s: conditions %v, want %v", tt.name, got, want)
		}
	}
	if _, ok := Decide(Facts{}); ok {
		t.Error("1: an unknown Capacity was found")
	}
	// The word of an engine that is too old proves nothing, neither that something works nor that it is gone.
	for _, tt := range tests {
		tt.facts.EvidenceAt, tt.facts.EvidenceOld = time.Date(2026, 12, 24, 10, 6, 0, 0, time.UTC), true
		s, _ := Decide(tt.facts)
		onGitLab := tt.phase == Requested || tt.phase == Rejected
		if onGitLab && s.Phase != tt.phase || !onGitLab && (s.Phase != Unknown || s.Reason != "evidence_stale") {
			t.Errorf("%s, with old evidence: %s, %s", tt.name, s.Phase, s.Reason)
		}
		if s.Conditions[0].Status != tt.accepted {
			t.Errorf("%s, with old evidence: %+v", tt.name, s.Conditions[0])
		}
		for i, was := range []string{tt.applied, tt.available} {
			c := s.Conditions[i+1]
			if !onGitLab && (c.Status != "Unknown" || c.Reason != "evidence_stale" || !strings.HasPrefix(c.Message, "The last evidence is of 2026-12-24T10:06:00Z. It was "+was+" then, with the reason ")) {
				t.Errorf("%s, with old evidence: %+v", tt.name, c)
			}
		}
		if NameIsFree(tt.facts) {
			t.Errorf("%s: a name is free by old evidence", tt.name)
		}
	}
	if s, _ := Decide(on(Executed, with(Broken, "refused by GitLab"))); s.Conditions[2].Message != "refused by GitLab" {
		t.Errorf("the provider's message is lost: %+v", s.Conditions[2])
	}
	if s, _ := Decide(on(Executed, append(with(Broken, "broken"), Resource{State: Matching}))); s.Phase != Degraded {
		t.Error("an error is hidden by a resource that is not ready yet")
	}
}

func TestNameIsFree(t *testing.T) {
	gone := resources(Absent)
	for _, tt := range []struct {
		name  string
		facts Facts
		want  bool
	}{
		{"never requested", Facts{Resources: gone}, true},
		{"rejected", Facts{Action: Create, State: Closed, Resources: gone}, true},
		{"released", Facts{Action: Release, State: Merged, Execution: Executed, Resources: gone}, true},
		{"on main", Facts{OnMain: true, Resources: gone}, false},
		{"open creation", Facts{Action: Create, State: Open, Resources: gone}, false},
		{"release not executed", Facts{Action: Release, State: Merged, Execution: Awaiting, Resources: gone}, false},
		{"release not known", Facts{Action: Release, State: Merged, Execution: NotKnown, Resources: gone}, false},
		{"made by hand", Facts{Resources: resources(Different)}, false},
		{"unread", Facts{Resources: resources(Unread)}, false},
	} {
		if got := NameIsFree(tt.facts); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}

func TestSameRecord(t *testing.T) {
	old := Record{Capacity: "namespace.x", Kind: "namespace", Name: "x", Action: Release, Agent: "alice"}
	other := old
	other.Agent = "bob"
	if !old.Same(old) || old.Same(other) {
		t.Error("without an id the name counts")
	}
	old.AgentID, other.AgentID = "agt-1", "agt-1"
	if !old.Same(other) {
		t.Error("an agent that was renamed is another one")
	}
	if other.AgentID = "agt-2"; old.Same(other) {
		t.Error("two agents are the same")
	}
	other = old
	if other.Action = Change; old.Same(other) {
		t.Error("two actions are the same")
	}
}

// A file that a2p did not understand has no parameters, which is not the same as an empty set.
func TestNoParameters(t *testing.T) {
	var read struct{ None, Empty Parameters }
	if err := json.Unmarshal([]byte(`{"none":null,"empty":{}}`), &read); err != nil || read.None != nil || read.Empty == nil {
		t.Errorf("%v, %v, %v", read.None, read.Empty, err)
	}
}

// laterPlans is the table of plans of the tests' own kind.
var laterPlans = []Plan{{Name: "tiny", MemoryMiB: 16, StorageMiB: 64}, {Name: "large", MemoryMiB: 512, StorageMiB: 4096}}

// later is a kind of the tests' own, which a later version of the capability introduced, with
// more to check than a redis has. It has plans, a number, and can be attached.
func addLater(t *testing.T) *Kind {
	t.Helper()
	k := &Kind{
		Name: "later", Prefix: "later", Since: "2026-12-25", Description: "A kind of the tests.", ConnectsBy: "attachment",
		Parameters: []Parameter{
			planParameter(laterPlans),
			{Name: "size", Type: "integer", Required: true, Minimum: 1, Maximum: 9, Description: "Its size."},
		},
	}
	t.Cleanup(Add(k))
	return k
}

// A kind belongs to the version that introduced it: it exists from that version on.
func TestKindBelongsToAVersion(t *testing.T) {
	since := map[string]string{"namespace": "2026-12-24", "gitlab-group": "2026-12-24", "cache": "2026-12-24", "redis": "2026-12-25", "postgresql": "2026-12-25", "mysql": "2026-12-25", "rabbitmq": "2026-12-25", "kafka": "2026-12-25", "attachment": "2026-12-25", "object-storage": "2027-01-01", "access": "2027-01-01"}
	for _, k := range Kinds() {
		if k.Since != since[k.Name] {
			t.Errorf("%s came with %q, want %q: a kind that a2p had before the versions is of the first one", k.Name, k.Since, since[k.Name])
		}
		if k.In("2026-12-24") != (k.Since == "2026-12-24") || k.In("2026-12-25") != (k.Since <= "2026-12-25") || !k.In("2027-01-01") {
			t.Errorf("%s is missing from a version, or in one that is before its own", k.Name)
		}
	}
	if len(Kinds()) != len(since) {
		t.Errorf("%d kinds, and %d with a version here", len(Kinds()), len(since))
	}
	before := len(Kinds())
	k := addLater(t)
	if k.In("2026-12-24") || !k.In("2026-12-25") || !k.In("2027-01-01") {
		t.Errorf("a kind of 2026-12-25 is in 2026-12-24, or missing afterwards")
	}
	if Lookup("later") != k || len(Kinds()) != before+1 {
		t.Error("the kind is not in the table")
	}
	if found, name := ParseID("later.x"); found != k || name != "x" {
		t.Error("no Capacity can have its id")
	}
}

func TestAddedKindIsRemoved(t *testing.T) {
	before := len(Kinds())
	remove := Add(&Kind{Name: "passing"})
	remove()
	if Lookup("passing") != nil || Lookup("later") != nil || len(Kinds()) != before {
		t.Errorf("the table keeps a kind of a test: %d kinds", len(Kinds()))
	}
}

// The parameter plan is made from the table of plans: its values, the lengths of their names,
// and a description with the settings of each. A plan cannot be changed.
func TestPlanParameter(t *testing.T) {
	p := planParameter(redisPlans)
	want := Parameter{Name: "plan", Type: "string", Required: true, Minimum: 5, Maximum: 6, Values: []string{"small", "medium"}, Immutable: true, Description: p.Description}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("the plans of redis: %+v", p)
	}
	for _, text := range []string{"small has 64 MiB of memory and 512 MiB of storage", "medium has 256 MiB of memory and 2048 MiB of storage"} {
		if !strings.Contains(p.Description, text) {
			t.Errorf("the description %q does not state that %s", p.Description, text)
		}
	}
	if !strings.Contains(p.Description, "No plan has backups or a second pod") {
		t.Errorf("the description %q does not say what no plan has", p.Description)
	}
	for name, plans := range map[string][]Plan{"redis": redisPlans, "postgresql": postgresqlPlans, "mysql": mysqlPlans, "rabbitmq": rabbitmqPlans, "kafka": kafkaPlans} {
		if k := Lookup(name); !reflect.DeepEqual(k.Parameters, []Parameter{planParameter(plans)}) || !reflect.DeepEqual(k.Plans, plans) {
			t.Errorf("%s has other plans: %+v", name, k)
		}
	}
	if p := planParameter(laterPlans); p.Minimum != 4 || p.Maximum != 5 || !strings.Contains(p.Description, "tiny has 16 MiB of memory and 64 MiB of storage") {
		t.Errorf("the plans of the tests: %+v", p)
	}
}

// What every service has in common is made once, from the literal of the kind and its plans. A plan
// can limit the connections.
func TestService(t *testing.T) {
	plans := []Plan{{Name: "tiny", MemoryMiB: 16, StorageMiB: 64, MaxConnections: 5}, {Name: "large", MemoryMiB: 512, StorageMiB: 4096, MaxConnections: 50}}
	k := service(Kind{Name: "queue", Prefix: "q", Description: "A kind of the tests.", ConnectsBy: "attachment", SecretKeys: []string{"host", "vhost"}}, plans)
	t.Cleanup(Add(k))
	if k.Since != "2026-12-25" || !reflect.DeepEqual(k.Parameters, []Parameter{planParameter(plans)}) {
		t.Fatalf("a service: %+v", k)
	}
	if said := k.Parameters[0].Description; !strings.Contains(said, "tiny has 16 MiB of memory, 64 MiB of storage and 5 connections, large has 512 MiB of memory, 4096 MiB of storage and 50 connections. No plan has") {
		t.Errorf("the plans of a kind that limits the connections: %s", said)
	}
}

// What a kind says: values and immutable are absent when a parameter has none.
func TestParameterJSON(t *testing.T) {
	plain, _ := json.Marshal(namespace.Parameters[0])
	if strings.Contains(string(plain), "values") || strings.Contains(string(plain), "immutable") {
		t.Errorf("a parameter without listed values: %s", plain)
	}
	listed, _ := json.Marshal(planParameter(laterPlans))
	if !strings.Contains(string(listed), `"minimum":4,"maximum":5,"values":["tiny","large"],"immutable":true`) {
		t.Errorf("a parameter with listed values: %s", listed)
	}
	for _, k := range Kinds() {
		if (k.ConnectsBy == "attachment") != slices.Contains([]string{"redis", "postgresql", "mysql", "rabbitmq", "kafka"}, k.Name) {
			t.Errorf("%s connects by %q", k.Name, k.ConnectsBy)
		}
	}
}

func TestListedValues(t *testing.T) {
	k := addLater(t)
	if p, problems := k.Check("", raw(t, `{"plan": "tiny", "size": 1}`)); len(problems) > 0 || p["plan"] != "tiny" {
		t.Fatalf("%v, %v", p, problems)
	}
	for body, want := range map[string]string{
		`{"plan": "huge", "size": 1}`:  "tiny, large",
		`{"plan": "Tiny", "size": 1}`:  "tiny, large",
		`{"plan": "small", "size": 1}`: "tiny, large", // a plan of another kind
		`{"plan": 5, "size": 1}`:       "must be a string",
		`{"size": 1}`:                  "required",
	} {
		p, problems := k.Check("", raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, want) {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	// A plan that a configuration adds is accepted when it is given, and the message names none of them.
	if p, problems := k.Check("", raw(t, `{"plan": "huge", "size": 1}`), "huge"); len(problems) > 0 || p["plan"] != "huge" {
		t.Errorf("a plan of the configuration: %v, %v", p, problems)
	}
	if _, problems := k.Check("", raw(t, `{"plan": "hug", "size": 1}`), "huge"); len(problems) != 1 || !strings.HasSuffix(problems[0].Content, "tiny, large, or another one that is listed for you") {
		t.Errorf("no plan, beside one of the configuration: %v", problems)
	}
	// The owner of main may go beyond a range. Which plans there are, only the reader of a file knows.
	if err := k.Fits(Parameters{"plan": "large", "size": 500}); err != nil {
		t.Errorf("a file beyond the range: %v", err)
	}
	if err := k.Fits(Parameters{"plan": "huge", "size": 1}); err != nil {
		t.Errorf("a plan of a configuration: %v", err)
	}
	for _, plan := range []any{"Huge!", "../x", "", 5} {
		if err := k.Fits(Parameters{"plan": plan, "size": 1}); err == nil {
			t.Errorf("%v was taken for a plan", plan)
		}
	}
}

// A value that the kind lists and the policy does not is refused, with the allowed ones.
func TestNotAllowed(t *testing.T) {
	k := addLater(t)
	asked := Parameters{"plan": "large", "size": 1}
	got := k.NotAllowed(asked, map[string][]string{"plan": {"tiny"}})
	if len(got) != 1 || got[0].Path != "$.parameters.plan" || !strings.Contains(got[0].Content, "tiny") || strings.Contains(got[0].Content, "large") {
		t.Errorf("a plan that the policy does not list: %v", got)
	}
	for name, values := range map[string]map[string][]string{
		"listed":  {"plan": {"tiny", "large"}},
		"no list": nil,
	} {
		if got := k.NotAllowed(asked, values); len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A change cannot change an immutable parameter. Every one it would change is reported.
func TestChangesImmutable(t *testing.T) {
	k := addLater(t)
	main := Parameters{"plan": "tiny", "size": 1}
	if got := k.ChangesImmutable(main, Parameters{"plan": "large", "size": 2}); len(got) != 1 || got[0].Path != "$.parameters.plan" {
		t.Errorf("another plan: %v", got)
	}
	if got := k.ChangesImmutable(main, Parameters{"plan": "tiny", "size": 2}); len(got) != 0 {
		t.Errorf("another size: %v", got)
	}
	if got := namespace.ChangesImmutable(Parameters{"pods": 1}, Parameters{"pods": 2}); len(got) != 0 {
		t.Errorf("a namespace: %v", got)
	}
}

// What the description of a redis must state (capacity-redis, "Stated limits of a redis"), and
// what the merge request of its release says is lost.
func TestRedisSaysItsLimits(t *testing.T) {
	k := Lookup("redis")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"shows as reconciling until it starts or the redis is released",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "redis.a2p-redis-NAME.svc:6379") || strings.Contains(k.Description, "no password") {
		t.Errorf("where it is, and that it needs a credential: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "redis.orders", "redis", "orders", Release, nil
	description := release.Description("")
	for _, lost := range []string{"**Merging destroys the redis", "its keys, its volume and its users", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}
