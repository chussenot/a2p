package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
)

const (
	cachesApplication = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-caches"
	cachePath         = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-cache-x"
	cacheNamespace    = "/api/v1/namespaces/a2p-cache-x"
	cacheX            = "/v1/capacities/cache.x"
	createCache       = `{"kind":"cache","name":"x","parameters":{"memory_mib":32}}`
)

// installed is what Argo CD reports of the Application of a cache.
type installed struct {
	memory   int // of the source it wants, compared and synchronised, unless set apart
	compared int
	synced   int

	sync, health, condition, operation string
	refused                            string // Kubernetes' message about an object
	edit                               func(string) string
}

func (w *world) installed(i installed) {
	source := func(memory int) string {
		if memory == 0 {
			memory = i.memory
		}
		content, err := withModule("cache").Render("x", w.id("alice"), capacity.Parameters{"memory_mib": memory})
		if err != nil {
			w.t.Fatal(err)
		}
		return sourceOf(w.t, content)
	}
	conditions := "null"
	if i.condition != "" {
		conditions = fmt.Sprintf(`[{"type":"OrphanedResourceWarning","message":"unrelated"},{"type":%q,"message":"cannot render"}]`, i.condition)
	}
	resources := `[{"kind":"Service","status":"Synced","message":"created"}]`
	if i.refused != "" {
		resources = fmt.Sprintf(`[{"kind":"Service","status":"Synced","message":"created"},{"kind":"Deployment","status":"SyncFailed","message":%q}]`, i.refused)
	}
	app := fmt.Sprintf(`{"metadata":{"annotations":{"a2p.chussenot.github.io/owner":%q}},"spec":{"source":%s},"status":{
		"sync":{"status":%q,"comparedTo":{"source":%s}},"health":{"status":%q},"conditions":%s,
		"operationState":{"phase":%q,"message":"one or more objects failed","syncResult":{"source":%s,"resources":%s}}}}`,
		w.id("alice"), source(0), i.sync, source(i.compared), i.health, conditions, i.operation, source(i.synced), resources)
	if i.edit != nil {
		app = i.edit(app)
	}
	w.kube.edit(func() { w.kube.objects[cachePath] = app })
}

// sourceOf is what the file of an Application installs.
func sourceOf(t *testing.T, file []byte) string {
	var app struct {
		Spec struct {
			Source json.RawMessage `json:"source"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(file, &app); err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, app.Spec.Source); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

// applicationPath is where Kubernetes has an Application.
func applicationPath(name string) string {
	return "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/" + name
}

// parent makes a2p-caches report the revision it compared and, unless status is empty, the cache.
func (w *world) parent(compared int, status string) {
	w.delivers(cachesApplication, "a2p-cache-x", compared, status)
}

// delivers makes the Application that holds what agents requested of a kind report the revision
// it compared and, unless status is empty, the Application of one Capacity.
func (w *world) delivers(parent, child string, compared int, status string) {
	resources := "[]"
	if status != "" {
		resources = fmt.Sprintf(`[{"kind":"Application","namespace":"argocd","name":%q,"status":%q}]`, child, status)
	}
	w.kube.edit(func() {
		w.kube.objects[parent] = fmt.Sprintf(`{"status":{"sync":{"revision":%q},"resources":%s}}`, sha(compared), resources)
	})
}

func newCacheWorld(t *testing.T) *world {
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"cache":{},"namespace":{"max":{"cpu_millicores":1000}}}}`)
	w.policy("bob", `{"kinds":{"cache":{},"namespace":{}}}`)
	return w
}

func (w *world) cache(phase string) reply {
	w.t.Helper()
	w.observe()
	a := w.get("alice", cacheX)
	if a.phase() != phase {
		w.t.Fatalf("phase %q, want %q: %s", a.phase(), phase, a.raw)
	}
	return a
}

// The table of the design, one case per row, for a cache of 32 MiB that is on main and
// executed. Its namespace does not exist, which changes nothing.
func TestCacheEvidence(t *testing.T) {
	replace := func(old, with string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, with, 1) }
	}
	for _, tt := range []struct {
		name  string
		app   *installed
		phase string
		says  string
	}{
		{"absent", nil, "drifted differs_from_main", ""},
		{"other values", &installed{memory: 64, sync: "Synced", health: "Healthy"}, "drifted differs_from_main", ""},
		{"a value added by hand", &installed{memory: 32, sync: "Synced", health: "Healthy", edit: replace(`"helm":{`, `"helm":{"releaseName":"other",`)}, "drifted differs_from_main", ""},
		{"another owner", &installed{memory: 32, sync: "Synced", health: "Healthy", edit: replace(`io/owner":"`, `io/owner":"another`)}, "drifted differs_from_main", ""},
		{"being deleted", &installed{memory: 32, sync: "Synced", health: "Healthy", edit: replace(`"metadata":{`, `"metadata":{"deletionTimestamp":"2026-12-24T00:00:00Z",`)}, "drifted differs_from_main", ""},
		{"status of the values before", &installed{memory: 32, compared: 16, sync: "Synced", health: "Healthy"}, "reconciling awaiting_provider", "has not looked"},
		{"works", &installed{memory: 32, sync: "Synced", health: "Healthy"}, "ready observed", ""},
		{"cannot be rendered", &installed{memory: 32, sync: "Unknown", health: "Healthy", condition: "ComparisonError"}, "degraded provider_error", "Argo CD: cannot render"},
		{"a warning", &installed{memory: 32, sync: "OutOfSync", health: "Missing", condition: "SharedResourceWarning"}, "reconciling awaiting_provider", "OutOfSync, Missing"},
		{"cannot be applied", &installed{memory: 32, sync: "OutOfSync", health: "Missing", operation: "Failed"}, "degraded provider_error", "one or more objects failed"},
		{"refused, will retry", &installed{memory: 32, sync: "OutOfSync", health: "Missing", operation: "Running", refused: "admission says no"}, "degraded provider_error", "Argo CD: admission says no"},
		{"the values before were refused", &installed{memory: 32, synced: 16, sync: "OutOfSync", health: "Healthy", operation: "Running", refused: "admission says no"}, "reconciling awaiting_provider", "OutOfSync"},
		{"operation in error", &installed{memory: 32, sync: "OutOfSync", health: "Missing", operation: "Error"}, "degraded provider_error", "one or more objects failed"},
		{"the values before could not be applied", &installed{memory: 32, synced: 16, sync: "OutOfSync", health: "Healthy", operation: "Failed"}, "reconciling awaiting_provider", "OutOfSync"},
		{"pod that does not start", &installed{memory: 32, sync: "Synced", health: "Degraded"}, "degraded provider_error", "did not start"},
		{"pod that fails later", &installed{memory: 32, sync: "Synced", health: "Progressing", operation: "Succeeded"}, "reconciling awaiting_provider", "Progressing"},
		{"an earlier operation failed", &installed{memory: 32, sync: "Synced", health: "Progressing", operation: "Failed"}, "reconciling awaiting_provider", "Progressing"},
		{"changed by hand", &installed{memory: 32, sync: "OutOfSync", health: "Healthy", operation: "Succeeded"}, "reconciling awaiting_provider", "OutOfSync"},
		{"nothing installed yet", &installed{memory: 32, sync: "OutOfSync", health: "Missing"}, "reconciling awaiting_provider", "Missing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newCacheWorld(t)
			w.want(w.send("alice", http.MethodPost, capacities, createCache, 1), 202, "")
			w.gitlab.merge(1)
			w.parent(2, "Synced")
			if tt.app != nil {
				w.installed(*tt.app)
			}
			a := w.cache(tt.phase)
			w.observed(t, a)
			if !strings.Contains(a.raw, tt.says) {
				t.Errorf("%q is not in %s", tt.says, a.raw)
			}
		})
	}
}

func TestCacheLifecycle(t *testing.T) {
	w := newCacheWorld(t)
	for _, memory := range []string{"8", "512"} {
		a := w.send("alice", http.MethodPost, capacities, strings.Replace(createCache, "32", memory, 1), 1)
		w.want(a, 200, "invalid_parameters")
		if a.message()["path"] != "$.parameters.memory_mib" {
			t.Errorf("path: %v", a.message())
		}
	}
	if kinds := w.get("alice", "/v1/kinds").raw; !strings.Contains(kinds, "every pod of the cluster can read and write it: not for secrets") {
		t.Errorf("the missing access control is not stated: %s", kinds)
	}
	w.want(w.send("alice", http.MethodPost, capacities, createCache, 1), 202, "")
	w.gitlab.merge(1) // commit 2
	content := w.gitlab.files["platform/a2p-caches/x.json"]
	if owner, p, err := withModule("cache").Parse("x", []byte(content)); err != nil || owner != w.id("alice") || p["memory_mib"] != 32 ||
		!strings.Contains(content, "resources-finalizer.argocd.argoproj.io") {
		t.Errorf("%v: %s", err, content)
	}
	w.parent(1, "")
	w.cache("provisioning awaiting_execution")
	w.parent(2, "Synced")
	w.kube.edit(func() { w.kube.objects[cachePath] = content })
	w.cache("reconciling awaiting_provider")
	w.installed(installed{memory: 32, sync: "Synced", health: "Healthy"})
	namespace := func(phase string) {
		w.kube.edit(func() { w.kube.objects[cacheNamespace] = fmt.Sprintf(`{"status":{"phase":%q}}`, phase) })
	}
	namespace("Active")
	if a := w.cache("ready observed"); !strings.Contains(a.raw, `{"kind":"Namespace","name":"a2p-cache-x","state":"matching"}`) {
		t.Errorf("the namespace is not listed: %s", a.raw)
	}

	w.want(w.send("alice", http.MethodPut, cacheX, `{"parameters":{"memory_mib":64}}`, 2), 202, "")
	w.gitlab.merge(2) // commit 3
	w.cache("provisioning awaiting_execution")
	w.parent(3, "Synced")
	w.installed(installed{memory: 64, compared: 32, sync: "Synced", health: "Healthy"})
	w.cache("reconciling awaiting_provider")
	w.installed(installed{memory: 64, sync: "Synced", health: "Healthy"})
	w.cache("ready observed")

	w.want(w.send("alice", http.MethodPost, cacheX+"/release", "", 3), 202, "")
	if !strings.Contains(w.gitlab.requests[2].description, "Merging destroys the cache and everything it holds") {
		t.Errorf("the owner is not told what is lost: %s", w.gitlab.requests[2].description)
	}
	w.gitlab.merge(3) // commit 4
	w.cache("releasing awaiting_execution")
	w.parent(4, "")
	w.kube.edit(func() { delete(w.kube.objects, cachePath) })
	namespace("Terminating")
	w.cache("releasing awaiting_provider")
	w.want(w.send("bob", http.MethodPost, capacities, createCache, 4), 200, "name_unavailable")
	w.kube.edit(func() { delete(w.kube.objects, cacheNamespace) })
	w.cache("released resources_gone")
	w.want(w.send("bob", http.MethodPost, capacities, createCache, 4), 202, "")
}
