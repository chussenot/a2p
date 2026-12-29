package server

import (
	"cmp"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	groupsApplication = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-groups"
	groupPath         = "/apis/groups.gitlab.m.crossplane.io/v1alpha1/namespaces/a2p-groups/groups/a2p-group-data"
	data              = "/v1/capacities/gitlab-group.data"
	createGroup       = `{"kind":"gitlab-group","name":"data","parameters":{"description":"Data team"}}`
)

// argo is what Argo CD reports of the Application that holds the groups.
type argo struct {
	compared          int    // the commit it compared
	own               string // the status of the group, empty when it is not listed
	phase             string // of the last operation
	operation         int    // its commit
	result, message   string // the group's entry in its result
	condition         string // an error of the comparison
	operationsMessage string
	revision          string // compared, when it is not a commit
	began, ended      string // the operation, in JSON
	history           string // the operations that succeeded, in JSON
}

func (a argo) json() string {
	entry := func(status, message string) string {
		other := `{"kind":"Group","namespace":"a2p-groups","name":"a2p-group-other","status":"SyncFailed","message":"about other"}`
		if status == "" {
			return "[" + other + "]"
		}
		return fmt.Sprintf(`[%s,{"kind":"Group","namespace":"a2p-groups","name":"a2p-group-data","status":%q,"message":%q}]`, other, status, message)
	}
	conditions, revision := "null", sha(a.compared)
	if a.condition != "" {
		conditions, revision = fmt.Sprintf(`[{"type":"ComparisonError","message":%q}]`, a.condition), ""
	}
	if a.revision != "" {
		revision = a.revision
	}
	return fmt.Sprintf(`{"status":{"conditions":%s,"sync":{"revision":%q},"resources":%s,
		"operationState":{"phase":%q,"message":%q,"startedAt":%s,"finishedAt":%s,"operation":{"sync":{"revision":%q}},"syncResult":{"revision":%q,"resources":%s}},"history":%s}}`,
		conditions, revision, entry(a.own, ""), a.phase, a.operationsMessage, cmp.Or(a.began, "null"), cmp.Or(a.ended, "null"), sha(a.operation), sha(a.operation), entry(a.result, a.message), cmp.Or(a.history, "null"))
}

func (w *world) argo(a argo) { w.kube.edit(func() { w.kube.objects[groupsApplication] = a.json() }) }

// crossplane makes the object as Crossplane leaves it.
func (w *world) crossplane(description string, generation, observed int, synced, ready string) {
	w.kube.edit(func() {
		w.kube.objects[groupPath] = fmt.Sprintf(`{"metadata":{"generation":%d,"annotations":{"a2p.chussenot.github.io/owner":%q}},
			"spec":{"forProvider":{"name":"a2p-group-data","path":"a2p-group-data","description":%q,"visibility":"private","projectCreationLevel":"maintainer"}},
			"status":{"conditions":[{"type":"Synced","status":%q,"observedGeneration":%d,"message":"cannot create: 400"},{"type":"Ready","status":%q}]}}`,
			generation, w.id("alice"), description, synced, observed, ready)
	})
}

// newGroupWorld is a world where alice and bob may request groups.
func newGroupWorld(t *testing.T) *world {
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"gitlab-group":{},"namespace":{"max":{"cpu_millicores":1000}}}}`)
	w.policy("bob", `{"kinds":{"gitlab-group":{},"namespace":{}}}`)
	return w
}

func (w *world) group(phase string) reply {
	w.t.Helper()
	w.observe()
	a := w.get("alice", data)
	if a.phase() != phase {
		w.t.Fatalf("phase %q, want %q: %s", a.phase(), phase, a.raw)
	}
	return a
}

func applied(a reply) (status, message string) {
	c := a.capacity()["conditions"].([]any)[1].(map[string]any)
	return c["status"].(string), c["message"].(string)
}

// The table of the design, one case per row, on a creation that was merged as commit 2 while
// the resource does not exist.
func TestDelivery(t *testing.T) {
	for _, tt := range []struct {
		name            string
		argo            *argo
		phase           string
		status, message string // of Applied
	}{
		{"no Application", nil, "unknown execution_unknown", "Unknown", "Argo CD has no Application a2p-groups."},
		{"comparison error", &argo{condition: "about other"}, "failed execution_failed", "False", "The owner has its message"},
		{"compared a commit GitLab does not have", &argo{compared: 99}, "unknown execution_unknown", "Unknown", "Argo CD does not say"},
		{"compared something that is not a commit", &argo{revision: "HEAD"}, "unknown execution_unknown", "Unknown", "Argo CD does not say"},
		{"compared an older commit", &argo{compared: 1, phase: "Succeeded", operation: 1}, "provisioning awaiting_execution", "False", "has not read it from GitLab yet"},
		{"synchronised", &argo{compared: 3, own: "Synced", phase: "Failed", operation: 3}, "drifted differs_from_main", "True", "applied"},
		{"refused, will retry", &argo{compared: 2, own: "OutOfSync", phase: "Running", operation: 2, result: "SyncFailed", message: "admission says no"}, "failed execution_failed", "False", "admission says no"},
		{"changed since the operation", &argo{compared: 2, own: "OutOfSync", phase: "Succeeded", operation: 2, result: "Synced"}, "drifted differs_from_main", "True", "applied"},
		{"operation failed for another", &argo{compared: 2, own: "OutOfSync", phase: "Failed", operation: 2, operationsMessage: "about other"}, "failed execution_failed", "False", "The owner has its message"},
		{"operation in error", &argo{compared: 2, phase: "Error", operation: 3}, "failed execution_failed", "False", "The owner has its message"},
		{"operation of before", &argo{compared: 2, own: "OutOfSync", phase: "Failed", operation: 1, result: "SyncFailed", message: "of before"}, "provisioning executing", "False", "is applying"},
		{"operation under way", &argo{compared: 2, own: "OutOfSync", phase: "Running", operation: 2}, "provisioning executing", "False", "is applying"},
		{"not listed yet", &argo{compared: 2}, "provisioning executing", "False", "is applying"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newGroupWorld(t)
			w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
			w.gitlab.merge(1) // commit 2
			w.gitlab.edit(func() { w.gitlab.head = 5 })
			if tt.argo != nil {
				w.argo(*tt.argo)
			}
			a := w.group(tt.phase)
			w.observed(t, a)
			if status, message := applied(a); status != tt.status || !strings.Contains(message, tt.message) {
				t.Errorf("Applied is %s: %s", status, message)
			}
			if strings.Contains(a.raw, "other") {
				t.Errorf("another agent's Capacity is named: %s", a.raw)
			}
			if tt.argo != nil && tt.argo.condition+tt.argo.operationsMessage != "" && !strings.Contains(w.logs.String(), "about other") {
				t.Error("Argo CD's message is not logged")
			}
		})
	}
}

func TestArgoCDUnavailable(t *testing.T) {
	w := newGroupWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
	w.gitlab.merge(1)
	w.crossplane("Data team", 1, 1, "True", "True")
	// The resources decide alone when they match.
	if status, message := applied(w.group("ready observed")); status != "Unknown" || !strings.Contains(message, "Argo CD") {
		t.Errorf("Applied is %s: %s", status, message)
	}
	w.argo(argo{compared: 99, own: "Synced"})
	if status, _ := applied(w.group("ready observed")); status != "Unknown" {
		t.Errorf("Applied is %s", status)
	}
	w.gitlab.set(on(http.MethodGet, "/merge_base", 500), nil)
	w.group("ready observed")
	if n := w.query("SELECT observation_failures::text FROM capacity"); n != "1" {
		t.Errorf("%s observations failed", n)
	}
}

func TestGroupLifecycle(t *testing.T) {
	w := newGroupWorld(t)
	w.gitlab.edit(func() { w.gitlab.files["platform/gitlab-groups/platform.yaml"] = "by hand" })
	a := w.send("alice", http.MethodPost, capacities, createGroup, 1)
	w.want(a, 202, "")
	if a.body["receipt"].(map[string]any)["id"] != "gitlab-group.data" {
		t.Errorf("receipt: %s", a.raw)
	}
	w.group("requested awaiting_merge")
	w.gitlab.merge(1)
	content := w.gitlab.files["platform/a2p-groups/data.json"]
	if owner, p, err := withModule("gitlab-group").Parse("data", []byte(content)); err != nil || owner != w.id("alice") || p["description"] != "Data team" {
		t.Errorf("%v: %s", err, content)
	}
	w.argo(argo{compared: 1})
	w.group("provisioning awaiting_execution")
	w.argo(argo{compared: 2, own: "Synced", phase: "Succeeded", operation: 2, result: "Synced"})
	w.kube.edit(func() { w.kube.objects[groupPath] = content })
	w.group("reconciling awaiting_provider") // no condition yet
	w.crossplane("Data team", 2, 1, "True", "True")
	w.group("reconciling awaiting_provider") // a condition of the generation before
	w.crossplane("Data team", 2, 1, "False", "True")
	w.group("reconciling awaiting_provider")
	w.crossplane("Data team", 2, 2, "True", "False")
	w.group("reconciling awaiting_provider")
	w.crossplane("Data team", 2, 2, "False", "False")
	if a := w.group("degraded provider_error"); !strings.Contains(a.raw, "cannot create: 400") {
		t.Errorf("Crossplane's message is lost: %s", a.raw)
	}
	w.crossplane("Data team", 2, 2, "True", "True")
	a = w.group("ready observed")
	if c := a.capacity()["conditions"].([]any); c[1].(map[string]any)["source"] != "argocd" || c[2].(map[string]any)["source"] != "crossplane" {
		t.Errorf("sources: %v", c)
	}
	// Another Capacity's synchronisation runs, then fails.
	for _, phase := range []string{"Running", "Failed"} {
		w.gitlab.edit(func() { w.gitlab.head = 3 })
		w.argo(argo{compared: 3, own: "Synced", phase: phase, operation: 3})
		if status, _ := applied(w.group("ready observed")); status != "True" {
			t.Errorf("Applied is %s", status)
		}
	}
	w.crossplane("Changed by hand", 3, 3, "True", "True")
	w.group("drifted differs_from_main")
	w.crossplane("Data team", 3, 3, "True", "True")
	for _, change := range [][2]string{
		{`"generation"`, `"deletionTimestamp":"2026-12-24T00:00:00Z","generation"`},
		{`"private"`, `"public"`},
		{`io/owner":"`, `io/owner":"another`},
		{`"path":"a2p-group-data"`, `"path":"elsewhere"`},
	} {
		w.crossplane("Data team", 3, 3, "True", "True")
		w.kube.edit(func() {
			w.kube.objects[groupPath] = strings.Replace(w.kube.objects[groupPath], change[0], change[1], 1)
		})
		if a := w.group("drifted differs_from_main"); !strings.Contains(a.raw, `"state":"different"`) {
			t.Errorf("%s: %s", change[1], a.raw)
		}
	}
	w.crossplane("Data team", 3, 3, "True", "True")

	w.want(w.send("alice", http.MethodPut, data, `{"parameters":{"description":"Data people"}}`, 2), 202, "")
	w.gitlab.merge(2) // commit 4
	w.group("provisioning awaiting_execution")
	w.argo(argo{compared: 4, own: "Synced", phase: "Succeeded", operation: 4, result: "Synced"})
	w.crossplane("Data people", 4, 4, "True", "True")
	w.group("ready observed")

	w.want(w.send("alice", http.MethodPost, data+"/release", "", 3), 202, "")
	if !strings.Contains(w.gitlab.requests[2].description, "Merging destroys the group") {
		t.Error("the owner is not told what is destroyed")
	}
	w.gitlab.merge(3) // commit 5
	w.group("releasing awaiting_execution")
	w.argo(argo{compared: 5, own: "OutOfSync", phase: "Running", operation: 5})
	w.group("releasing executing")
	w.argo(argo{compared: 5, phase: "Succeeded", operation: 5})
	w.group("releasing awaiting_provider")
	w.kube.edit(func() { delete(w.kube.objects, groupPath) })
	a = w.group("released resources_gone")
	if m := a.capacity()["conditions"].([]any)[2].(map[string]any)["message"].(string); !strings.Contains(m, "GitLab keeps the group") {
		t.Errorf("the delay of GitLab is not stated: %s", m)
	}
	// A later synchronisation for another changes nothing.
	w.gitlab.edit(func() { w.gitlab.head = 6 })
	w.argo(argo{compared: 6, phase: "Failed", operation: 6})
	w.group("released resources_gone")
	w.want(w.send("bob", http.MethodPost, capacities, createGroup, 4), 202, "")
	if w.gitlab.files["platform/gitlab-groups/platform.yaml"] != "by hand" {
		t.Error("a group written by hand has changed")
	}
}

func TestGroupInput(t *testing.T) {
	w := newGroupWorld(t)
	for _, description := range []string{"", strings.Repeat("a", 201), "/merge", "a\n/merge", "@root", "a`b"} {
		body := fmt.Sprintf(`{"kind":"gitlab-group","name":"data","parameters":{"description":%q}}`, description)
		a := w.send("alice", http.MethodPost, capacities, body, 1)
		w.want(a, 200, "invalid_parameters")
		if a.message()["path"] != "$.parameters.description" {
			t.Errorf("path: %v", a.message())
		}
	}
	w.wantWrites(0)
}
