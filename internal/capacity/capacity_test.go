package capacity

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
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
	if k == nil || name != "team-a" || k.ResourceName(name) != "a2p-ns-team-a" || k.Path(name) != "terraform/platform/capacity/team-a.json" {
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
	p, problems := namespace.Check(raw(t, good))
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
		p, problems := namespace.Check(raw(t, body))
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
		if _, problems := k.Check(map[string]json.RawMessage{"description": quoted}); (len(problems) == 0) != ok {
			t.Errorf("%q: %v", value, problems)
		}
	}
	if _, problems := k.Check(raw(t, `{"description": 5}`)); len(problems) != 1 {
		t.Error("a number was accepted as text")
	}
}

func TestFile(t *testing.T) {
	p := Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}
	content, err := namespace.Render("team-a", "alice", p)
	if err != nil {
		t.Fatal(err)
	}
	if owner, got, err := namespace.Parse("team-a", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
		t.Errorf("%q, %v, %v", owner, got, err)
	}
	if _, p, err := namespace.Parse("team-a", []byte(`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 500}}`)); err != nil || p["pods"] != 500 {
		t.Errorf("the owner of main cannot go beyond the range: %v", err)
	}
	for _, content := range []string{
		``, `[]`, `{}`, `{"owner": "alice"}`, `{"owner": "Alice B", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`,
		`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": "5"}}`,
		`{"owner": "alice", "more": 1, "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`,
		`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}} {}`,
	} {
		if _, _, err := namespace.Parse("team-a", []byte(content)); err == nil {
			t.Errorf("accepted %s", content)
		}
	}
}

// What the tools behind each kind get, to the letter: Parse compares with Render, so it finds
// no mistake that both have.
func TestWhatEachKindWrites(t *testing.T) {
	for name, tt := range map[string]struct {
		p    Parameters
		want string
	}{
		"namespace": {Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, `{
			"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`},
		"gitlab-group": {Parameters{"description": "Data team"}, `{
			"apiVersion": "groups.gitlab.m.crossplane.io/v1alpha1", "kind": "Group",
			"metadata": {"name": "a2p-group-x", "namespace": "a2p-groups", "annotations": {"a2p.chussenot.github.io/owner": "alice"}},
			"spec": {
				"providerConfigRef": {"kind": "ClusterProviderConfig", "name": "default"},
				"forProvider": {"name": "a2p-group-x", "path": "a2p-group-x", "description": "Data team",
					"visibility": "private", "removeFinalizerOnPendingDeletion": true}}}`},
		"cache": {Parameters{"memory_mib": 32}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-cache-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/cache",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "memoryMiB": 32}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"redis": {Parameters{"plan": "small"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-redis-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/redis",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "small", "memoryMiB": 64, "storageMiB": 512}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"postgresql": {Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-pg-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/postgresql",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1024, "storageMiB": 4096, "maxConnections": 100}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"mysql": {Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-mysql-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/mysql",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1536, "storageMiB": 8192, "maxConnections": 100}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"rabbitmq": {Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-rmq-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/rabbitmq",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1024, "storageMiB": 4096}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"kafka": {Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-kafka-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/kafka",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 2048, "storageMiB": 8192}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
	} {
		if got, err := Lookup(name).Render("x", "alice", tt.p); err != nil || !sameJSON(got, []byte(tt.want)) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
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
		if got, ok := ParseDescription(r.Description()); !ok || !reflect.DeepEqual(got, r) {
			t.Errorf("from the description: %+v, %v", got, ok)
		}
		if got, ok := ParseDescription(strings.ReplaceAll(r.Description(), "\n", "\r\n")); !ok || got.Request != r.Request {
			t.Error("a description with CRLF is not read")
		}
		if strings.Contains(r.CommitMessage()+r.Description(), "0123456789012345678901") {
			t.Error("the key is recorded")
		}
	}
	message := administrators.CommitMessage()
	if !strings.HasSuffix(message, "\nA2P-Administrator: jane\n") || strings.Contains(message, "A2P-Request:") || !IsCommitOf(message, release.RequestID) ||
		!strings.HasPrefix(administrators.Description(), "Administrator `jane` asks to release the Capacity `namespace.team-a` of the agent `alice`") {
		t.Errorf("a release by an administrator: %s\n%s", message, administrators.Description())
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
	if !strings.Contains(release.Description(), "Merging destroys the namespace") || strings.Contains(record().Description(), "destroys") {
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
		if _, ok := ParseDescription(r.Description()); ok {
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
// more to check than a redis has. It has plans, a number, and can be attached. Its file is
// that of a namespace.
func addLater(t *testing.T) *Kind {
	t.Helper()
	k := &Kind{
		Name: "later", Prefix: "later", Since: "2026-12-25", Provisioner: "argocd", Description: "A kind of the tests.", Attachable: true,
		Parameters: []Parameter{
			planParameter(laterPlans),
			{Name: "size", Type: "integer", Required: true, Minimum: 1, Maximum: 9, Description: "Its size."},
		},
		directory: "platform/a2p-later", render: namespace.render, parse: namespace.parse,
	}
	t.Cleanup(Add(k))
	return k
}

// A kind belongs to the version that introduced it: it exists from that version on.
func TestKindBelongsToAVersion(t *testing.T) {
	since := map[string]string{"namespace": "2026-12-24", "gitlab-group": "2026-12-24", "cache": "2026-12-24", "redis": "2026-12-25", "postgresql": "2026-12-25", "mysql": "2026-12-25", "rabbitmq": "2026-12-25", "kafka": "2026-12-25", "attachment": "2026-12-25"}
	for _, k := range Kinds() {
		if k.Since != since[k.Name] {
			t.Errorf("%s came with %q, want %q: a kind that a2p had before the versions is of the first one", k.Name, k.Since, since[k.Name])
		}
		if k.In("2026-12-24") != (k.Since == "2026-12-24") || !k.In("2026-12-25") {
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
	remove := Add(&Kind{Name: "passing"})
	remove()
	if Lookup("passing") != nil || Lookup("later") != nil || len(Kinds()) != 9 {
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
	if p := planParameter(laterPlans); p.Minimum != 4 || p.Maximum != 5 || !strings.Contains(p.Description, "tiny has 16 MiB of memory and 64 MiB of storage") {
		t.Errorf("the plans of the tests: %+v", p)
	}
}

// What every service has in common is made once, from the literal of the kind, its port and its
// plans: where its file is, what the file states, how it is read back, where the service
// listens, and what the Secret of an attachment to it has. A plan can limit the connections.
func TestService(t *testing.T) {
	plans := []Plan{{Name: "tiny", MemoryMiB: 16, StorageMiB: 64, MaxConnections: 5}, {Name: "large", MemoryMiB: 512, StorageMiB: 4096, MaxConnections: 50}}
	k := service(Kind{Name: "queue", Prefix: "q", Description: "A kind of the tests.", Attachable: true, secretKeys: []string{"host", "vhost"}}, 5672, plans)
	t.Cleanup(Add(k))
	if k.Since != "2026-12-25" || k.Provisioner != "argocd" || k.Executes != "argocd" || k.Provides != "argocd" ||
		!reflect.DeepEqual(k.Parameters, []Parameter{planParameter(plans)}) || k.Path("orders") != "platform/a2p-queue/orders.json" {
		t.Fatalf("a service: %+v", k)
	}
	if said := k.Parameters[0].Description; !strings.Contains(said, "tiny has 16 MiB of memory, 64 MiB of storage and 5 connections, large has 512 MiB of memory, 4096 MiB of storage and 50 connections. No plan has") {
		t.Errorf("the plans of a kind that limits the connections: %s", said)
	}
	p := Parameters{"plan": "large"}
	content, err := k.Render("orders", "alice", p)
	want := `{
		"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
		"metadata": {"name": "a2p-q-orders", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
			"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
		"spec": {
			"project": "default",
			"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/queue",
				"helm": {"valuesObject": {"name": "orders", "owner": "alice", "plan": "large", "memoryMiB": 512, "storageMiB": 4096, "maxConnections": 50}}},
			"destination": {"server": "https://kubernetes.default.svc"},
			"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`
	if err != nil || !sameJSON(content, []byte(want)) {
		t.Errorf("the file of a service: %v\n%s", err, content)
	}
	if owner, got, err := k.Parse("orders", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
		t.Errorf("read back: %q, %v, %v", owner, got, err)
	}
	for name, edit := range map[string][2]string{
		"the connections of another plan": {`"maxConnections": 50`, `"maxConnections": 5`},
		"no connections":                  {`,` + "\n" + `          "maxConnections": 50`, ``},
	} {
		changed := strings.Replace(string(content), edit[0], edit[1], 1)
		if _, _, err := k.Parse("orders", []byte(changed)); err == nil || changed == string(content) {
			t.Errorf("a file with %s was read:\n%s", name, changed)
		}
	}
	if got, _ := json.Marshal(k.Connection("orders", p)); string(got) != `{"host":"queue.a2p-q-orders.svc","port":5672}` {
		t.Errorf("where a service listens: %s", got)
	}
	// The Secret of an attachment has the keys of the kind of its service, and a kind without keys has none to name.
	to := func(service string) string {
		got, _ := json.Marshal(Attachment.Connection("x", Parameters{"service": service, "namespace": "team-a", "alias": "cache", "rotation": 1}))
		return string(got)
	}
	if got := to("queue.orders"); got != `{"secret":{"namespace":"a2p-ns-team-a","name":"a2p-att-cache","keys":["host","vhost"]}}` {
		t.Errorf("the connection of an attachment to a service with keys of its own: %s", got)
	}
	for _, service := range []string{"cache.orders", "nosuchkind.orders", "orders"} {
		if got := to(service); got != "null" {
			t.Errorf("the connection of an attachment to %s: %s", service, got)
		}
	}
	// What an answer has is a copy: changing it changes nothing of the kind.
	Attachment.Connection("x", Parameters{"service": "queue.orders", "namespace": "team-a", "alias": "cache"}).(Credential).Secret.Keys[0] = "other"
	if k.secretKeys[0] != "host" {
		t.Error("the keys of the kind were changed through a connection")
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
		if k.Attachable != slices.Contains([]string{"redis", "postgresql", "mysql", "rabbitmq", "kafka"}, k.Name) {
			t.Errorf("%s is attachable: %v", k.Name, k.Attachable)
		}
	}
}

func TestListedValues(t *testing.T) {
	k := addLater(t)
	if p, problems := k.Check(raw(t, `{"plan": "tiny", "size": 1}`)); len(problems) > 0 || p["plan"] != "tiny" {
		t.Fatalf("%v, %v", p, problems)
	}
	for body, want := range map[string]string{
		`{"plan": "huge", "size": 1}`:  "tiny, large",
		`{"plan": "Tiny", "size": 1}`:  "tiny, large",
		`{"plan": "small", "size": 1}`: "tiny, large", // a plan of another kind
		`{"plan": 5, "size": 1}`:       "must be a string",
		`{"size": 1}`:                  "required",
	} {
		p, problems := k.Check(raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, want) {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	// The owner of main may go beyond a range, not beyond the list: a2p has no settings for another plan.
	if _, p, err := k.Parse("x", []byte(`{"owner": "alice", "parameters": {"plan": "large", "size": 500}}`)); err != nil || p["size"] != 500 {
		t.Errorf("a file beyond the range: %v", err)
	}
	if _, _, err := k.Parse("x", []byte(`{"owner": "alice", "parameters": {"plan": "huge", "size": 1}}`)); err == nil {
		t.Error("a file with a plan that is not listed was read")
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

// The kind redis: of 2026-12-25, attachable, with one parameter, its plan, whose settings the
// file states. Reading a file compares all of them.
func TestRedis(t *testing.T) {
	k := Lookup("redis")
	if k == nil || k.Since != "2026-12-25" || !k.Attachable || k.Provisioner != "argocd" || k.Executes != "argocd" || k.Provides != "argocd" ||
		!reflect.DeepEqual(k.Parameters, []Parameter{planParameter(redisPlans)}) {
		t.Fatalf("the kind redis: %+v", k)
	}
	if k.ResourceName("orders") != "a2p-redis-orders" || k.Path("orders") != "platform/a2p-redis/orders.json" {
		t.Errorf("a2p-redis-orders is %s, in %s", k.ResourceName("orders"), k.Path("orders"))
	}
	for body, want := range map[string]string{`{"plan": "large"}`: "small, medium", `{}`: "required", `{"plan": 64}`: "must be a string"} {
		p, problems := k.Check(raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, want) {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	if _, problems := k.Check(raw(t, `{"plan": "small", "memory_mib": 64}`)); len(problems) != 1 || problems[0].Path != "$.parameters.memory_mib" {
		t.Errorf("a setting of the plan as a parameter: %v", problems)
	}

	for plan, numbers := range map[string][2]string{"small": {`"memoryMiB": 64`, `"storageMiB": 512`}, "medium": {`"memoryMiB": 256`, `"storageMiB": 2048`}} {
		p := Parameters{"plan": plan}
		content, err := k.Render("orders", "alice", p)
		if err != nil || !strings.Contains(string(content), numbers[0]) || !strings.Contains(string(content), numbers[1]) || !strings.Contains(string(content), `"plan": "`+plan+`"`) {
			t.Errorf("the file of the plan %s: %v\n%s", plan, err, content)
		}
		if owner, got, err := k.Parse("orders", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
			t.Errorf("read back: %q, %v, %v", owner, got, err)
		}
	}
	good, _ := k.Render("orders", "alice", Parameters{"plan": "small"})
	for name, edit := range map[string][2]string{
		"the memory of another plan":  {`"memoryMiB": 64`, `"memoryMiB": 256`},
		"another storage":             {`"storageMiB": 512`, `"storageMiB": 513`},
		"a plan that is not listed":   {`"plan": "small"`, `"plan": "large"`},
		"no plan":                     {`"plan": "small",`, ``},
		"another name":                {`"name": "orders"`, `"name": "other"`},
		"another chart":               {`"path": "platform/redis"`, `"path": "platform/cache"`},
		"a value more":                {`"plan": "small"`, `"plan": "small", "image": "other"`},
		"no finalizer":                {`"resources-finalizer.argocd.argoproj.io"`, ``},
		"an Application of a cache":   {`"a2p-redis-orders"`, `"a2p-cache-orders"`},
		"a password among the values": {`"plan": "small"`, `"plan": "small", "password": "x"`},
	} {
		changed := strings.Replace(string(good), edit[0], edit[1], 1)
		if _, _, err := k.Parse("orders", []byte(changed)); err == nil || changed == string(good) {
			t.Errorf("a file with %s was read:\n%s", name, changed)
		}
	}
	// The file of a cache has no plan and no storage, as before.
	if content, _ := cache.Render("x", "alice", Parameters{"memory_mib": 64}); strings.Contains(string(content), "plan") || strings.Contains(string(content), "storageMiB") {
		t.Errorf("the file of a cache: %s", content)
	}

	problems := k.ChangesImmutable(Parameters{"plan": "small"}, Parameters{"plan": "medium"})
	if len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, "plan cannot be changed") {
		t.Errorf("a change of plan: %v", problems)
	}
}

// A connection is a reference, made from the kind, the name and the parameters: the address of
// a service inside the cluster, and never a credential. Only a kind that can be attached has one.
func TestConnection(t *testing.T) {
	redis := Lookup("redis")
	got, _ := json.Marshal(redis.Connection("orders", Parameters{"plan": "small"}))
	if string(got) != `{"host":"redis.a2p-redis-orders.svc","port":6379}` {
		t.Errorf("the connection of redis.orders: %s", got)
	}
	if without, _ := json.Marshal(redis.Connection("orders", nil)); string(without) != string(got) {
		t.Errorf("without parameters: %s", without)
	}
	for _, k := range Kinds() {
		if c := k.Connection("orders", nil); (c != nil) != k.Attachable {
			t.Errorf("%s, attachable %v, has the connection %v", k.Name, k.Attachable, c)
		}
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
	description := release.Description()
	for _, lost := range []string{"**Merging destroys the redis", "its keys, its volume and its users", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}
