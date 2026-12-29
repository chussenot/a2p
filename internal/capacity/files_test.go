package capacity_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
	"github.com/chussenot/a2p/internal/runplane/crossplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

func withModule(t *testing.T, kind string) runplanetest.Kind {
	r, err := runplane.NewRegistry(capacity.Kinds(), nil, nil, argocd.New(nil, nil), crossplane.New(nil, nil), terraform.New(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	return runplanetest.Of(r.For(kind), kind)
}

// The tree testdata/files is that of main: a file is where a2p writes it. connections.json has
// what each connection says: its attributes or its Secret, as 2026-12-25 does. Both were written before the engines had packages of their
// own, and no change may make them different: such a file is on somebody's main. A new kind adds
// its files.
func TestFilesOnMain(t *testing.T) {
	seen, connections := map[string]bool{}, map[string]any{}
	for kind, parameters := range runplanetest.Examples() {
		if capacity.Lookup(kind).Declared { // its module has files of its own to compare
			continue
		}
		k := withModule(t, kind)
		for i, p := range parameters {
			name := fmt.Sprintf("x%d", i)
			path := filepath.Join("testdata", "files", filepath.FromSlash(k.Path(name)))
			seen[path], connections[capacity.ID(kind, name)] = true, nil
			if c := k.Connection(name, p); c != nil && c.Secret != nil {
				connections[capacity.ID(kind, name)] = map[string]any{"secret": c.Secret}
			} else if c != nil {
				connections[capacity.ID(kind, name)] = c.Attributes
			}
			got, err := k.Render(name, runplanetest.Owner, p)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(path)
			if err != nil || string(want) != string(got) {
				t.Errorf("%s (%v) is now:\n%s", path, err, got)
				continue
			}
			owner, back, err := k.Parse(name, want)
			if err != nil || owner != runplanetest.Owner || !reflect.DeepEqual(back, p) {
				t.Errorf("%s is read as %s %v, %v", path, owner, back, err)
			}
		}
	}
	got, _ := json.MarshalIndent(connections, "", "  ")
	path := filepath.Join("testdata", "files", "connections.json")
	if want, err := os.ReadFile(path); err != nil || string(want) != string(got)+"\n" {
		t.Errorf("%s (%v) is now:\n%s", path, err, got)
	}
	seen[path] = true
	if err := filepath.WalkDir(filepath.Join("testdata", "files"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !seen[path] {
			t.Errorf("%s belongs to no example", path)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
	if kinds := slices.Sorted(maps.Keys(runplanetest.Examples())); len(kinds) != len(capacity.Kinds()) {
		t.Errorf("only %v have examples", kinds)
	}
}

// What the tools behind each kind get, to the letter: Parse compares with Render, so it finds
// no mistake that both have.
func TestWhatEachKindWrites(t *testing.T) {
	for name, tt := range map[string]struct {
		p    capacity.Parameters
		want string
	}{
		"namespace": {capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, `{
			"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`},
		"gitlab-group": {capacity.Parameters{"description": "Data team"}, `{
			"apiVersion": "groups.gitlab.m.crossplane.io/v1alpha1", "kind": "Group",
			"metadata": {"name": "a2p-group-x", "namespace": "a2p-groups", "annotations": {"a2p.chussenot.github.io/owner": "alice"}},
			"spec": {
				"providerConfigRef": {"kind": "ClusterProviderConfig", "name": "default"},
				"forProvider": {"name": "a2p-group-x", "path": "a2p-group-x", "description": "Data team",
					"visibility": "private", "removeFinalizerOnPendingDeletion": true}}}`},
		"cache": {capacity.Parameters{"memory_mib": 32}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-cache-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/cache",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "memoryMiB": 32}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"redis": {capacity.Parameters{"plan": "small"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-redis-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/redis",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "small", "memoryMiB": 64, "storageMiB": 512}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"postgresql": {capacity.Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-pg-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/postgresql",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1024, "storageMiB": 4096, "maxConnections": 100}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"mysql": {capacity.Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-mysql-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/mysql",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1536, "storageMiB": 8192, "maxConnections": 100}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"rabbitmq": {capacity.Parameters{"plan": "medium"}, `{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": {"name": "a2p-rmq-x", "namespace": "argocd", "annotations": {"a2p.chussenot.github.io/owner": "alice"},
				"finalizers": ["resources-finalizer.argocd.argoproj.io"]},
			"spec": {
				"project": "default",
				"source": {"repoURL": "http://gitlab.gitlab.svc/root/a2p.git", "targetRevision": "main", "path": "platform/rabbitmq",
					"helm": {"valuesObject": {"name": "x", "owner": "alice", "plan": "medium", "memoryMiB": 1024, "storageMiB": 4096}}},
				"destination": {"server": "https://kubernetes.default.svc"},
				"syncPolicy": {"automated": {"prune": true, "selfHeal": true}}}}`},
		"kafka": {capacity.Parameters{"plan": "medium"}, `{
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
		if got, err := withModule(t, name).Render("x", "alice", tt.p); err != nil || !runplanetest.SameJSON(got, []byte(tt.want)) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
}
