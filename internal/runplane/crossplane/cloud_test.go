package crossplane

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

// moduleOf is the module for the cloud of a placement.
func moduleOf(l runplane.Look) runplane.Module {
	if l.Placement.Provider == "gcp" {
		return NewGCP(&runplanetest.GitLab{})
	}
	return NewAWS(&runplanetest.GitLab{})
}

// cluster has objects by their path in the API.
type cluster map[string]map[string]any

func (c cluster) Get(_ context.Context, path string, into any) (bool, error) {
	object, there := c[path]
	if !there {
		return false, nil
	}
	content, err := json.Marshal(object)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(content, into)
}

// of is the managed resource of a kind, for a test to change.
func (c cluster) of(kind string) map[string]any {
	for _, object := range c {
		if object["kind"] == kind {
			return object
		}
	}
	return nil
}

// at is a member inside of objects.
func at(object any, names ...string) map[string]any {
	for _, name := range names {
		object = object.(map[string]any)[name]
	}
	return object.(map[string]any)
}

// condition sets one of an object of Crossplane.
func condition(object map[string]any, kind, status string, change map[string]any) {
	all, _ := at(object, "status")["conditions"].([]any)
	for _, c := range all {
		if c := c.(map[string]any); c["type"] == kind {
			c["status"] = status
			maps.Copy(c, change)
		}
	}
}

// recorded is a cluster with the objects of a file of testdata/, and with what Argo CD would say of the same. Those of AWS are what
// the providers 2.11.0 said of a simulated AWS (run-crossplane-on-aws, "What was tried"), with shorter ids. Those of Google Cloud
// were not made by Crossplane: they are the objects of the charts, with what Google's provider for Terraform 8.12.0 read back from a
// stand-in, in the form of the definitions 3.2.0 (add-object-storage-on-gcp, "What was tried").
func recorded(t *testing.T, file string, l runplane.Look) cluster {
	t.Helper()
	content, err := os.ReadFile("testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	for _, digit := range []string{"1", "2", "6"} {
		content = []byte(strings.ReplaceAll(string(content), `"cap-`+strings.Repeat(digit, 21)+`"`, `"cap-`+strings.Repeat(digit, 32)+`"`))
	}
	var objects []map[string]any
	if err := json.Unmarshal(content, &objects); err != nil {
		t.Fatal(err)
	}
	c := argo(t, l, l.OnMain)
	for _, object := range objects {
		c[wanted{kind: object["kind"].(string), api: object["apiVersion"].(string), name: at(object, "metadata")["name"].(string)}.path(l.Order)] = object
	}
	return c
}

// argo is a cluster in which Argo CD has applied main, with or without the Application of the Capacity.
func argo(t *testing.T, l runplane.Look, application bool) cluster {
	t.Helper()
	const applications = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/"
	content, err := moduleOf(l).Render(l.Order)
	var file map[string]any
	if err != nil || json.Unmarshal(content, &file) != nil {
		t.Fatalf("%s, %v", content, err)
	}
	of := []any{}
	c := cluster{}
	if application {
		of = append(of, map[string]any{"kind": "Application", "namespace": "argocd", "name": l.ResourceName(), "status": "Synced"})
		file["status"] = map[string]any{
			"sync": map[string]any{"status": "Synced", "comparedTo": map[string]any{"source": at(file, "spec", "source")}}, "health": map[string]any{"status": "Healthy"},
		}
		c[applications+l.ResourceName()] = file
	}
	c[applications+"a2p-placement-"+l.Placement.Name] = map[string]any{"status": map[string]any{
		"sync": map[string]any{"revision": l.Accepted}, "resources": of,
		"operationState": map[string]any{"phase": "Succeeded", "startedAt": "2026-12-29T04:53:00Z", "finishedAt": "2026-12-29T04:54:00Z", "syncResult": map[string]any{"revision": l.Accepted}},
	}}
	if l.Kind.Name == "access" {
		c["/api/v1/namespaces/a2p-ns-team-a"] = map[string]any{"metadata": map[string]any{"annotations": map[string]any{capacity.OwnerAnnotation: "alice"}}}
	}
	return c
}

// installing is an Application that has not made its resources, and what became of its operation.
func installing(phase string) func(cluster) {
	return func(c cluster) {
		for path, application := range c {
			if strings.Contains(path, "/applications/") && !strings.Contains(path, "a2p-placement-") {
				status := at(application, "status")
				at(status, "sync")["status"], at(status, "health")["status"] = "OutOfSync", "Missing"
				status["operationState"] = map[string]any{"phase": phase, "message": "the job begin failed", "syncResult": map[string]any{"source": at(application, "spec", "source")}}
			}
		}
	}
}

// judged is what a2p says of a Capacity in a cluster.
func judged(t *testing.T, l runplane.Look, c cluster) (runplane.Evidence, capacity.Status) {
	t.Helper()
	e, err := moduleOf(l).Observe(t.Context(), runplanetest.In(c, l))
	if err != nil {
		t.Fatal(err)
	}
	action := capacity.Create
	if !l.OnMain {
		action = capacity.Release
	}
	s, _ := capacity.Decide(capacity.Facts{OnMain: l.OnMain, Action: action, State: capacity.Merged, Execution: e.Execution, ExecutionMessage: e.Message, Resources: e.Resources})
	return e, s
}

// says has all that a2p says for a status.
func says(e runplane.Evidence, s capacity.Status) string {
	all := e.Message
	for _, c := range s.Conditions {
		all += "\n" + c.Message
	}
	for _, r := range e.Resources {
		all += "\n" + r.Kind + ": " + r.Message
	}
	return all
}
