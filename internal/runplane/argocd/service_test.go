package argocd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

// What every service has in common is made once, from the kind and its port: where its file is, what
// the file states, how it is read back, where the service listens, and what the Secret of an
// attachment to it has.
func TestService(t *testing.T) {
	added := &capacity.Kind{
		Name: "queue", Prefix: "q", ConnectsBy: "attachment", Interface: "amqp", SecretKeys: []string{"host", "vhost"},
		Plans:      []capacity.Plan{{Name: "tiny", MemoryMiB: 16, StorageMiB: 64, MaxConnections: 5}, {Name: "large", MemoryMiB: 512, StorageMiB: 4096, MaxConnections: 50}},
		Parameters: []capacity.Parameter{{Name: "plan", Type: "string", Values: []string{"tiny", "large"}}},
	}
	t.Cleanup(capacity.Add(added))
	formats["queue"] = service("queue", 5672)
	t.Cleanup(func() { delete(formats, "queue") })
	k := kind("queue")
	if k.Path("orders") != "platform/a2p-queue/orders.json" {
		t.Errorf("the file of a service is %s", k.Path("orders"))
	}
	p := capacity.Parameters{"plan": "large"}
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
	if err != nil || !runplanetest.SameJSON(content, []byte(want)) {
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
	if got, _ := json.Marshal(k.Connection("orders", p)); string(got) != `{"interface":"amqp","attributes":{"host":"queue.a2p-q-orders.svc","port":5672}}` {
		t.Errorf("where a service listens: %s", got)
	}
	// The Secret of an attachment has the keys of the kind of its service, and a kind without keys has none to name.
	to := func(service string) string {
		got, _ := json.Marshal(kind("attachment").Connection("x", capacity.Parameters{"service": service, "namespace": "team-a", "alias": "cache", "rotation": 1}))
		return string(got)
	}
	if got := to("queue.orders"); got != `{"interface":"amqp","secret":{"namespace":"a2p-ns-team-a","name":"a2p-att-cache","keys":["host","vhost"]}}` {
		t.Errorf("the connection of an attachment to a service with keys of its own: %s", got)
	}
	for _, service := range []string{"cache.orders", "nosuchkind.orders", "orders"} {
		if got := to(service); got != "null" {
			t.Errorf("the connection of an attachment to %s: %s", service, got)
		}
	}
	// What an answer has is a copy: changing it changes nothing of the kind.
	kind("attachment").Connection("x", capacity.Parameters{"service": "queue.orders", "namespace": "team-a", "alias": "cache"}).Secret.Keys[0] = "other"
	if k.SecretKeys[0] != "host" {
		t.Error("the keys of the kind were changed through a connection")
	}
}
