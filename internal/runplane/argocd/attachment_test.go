package argocd

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
)

// The file of the attachment orders-team-a, as platform/a2p-attachments/README.md shows it.
const attachmentFile = `{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "a2p-att-orders-team-a",
    "namespace": "argocd",
    "annotations": {
      "a2p.chussenot.github.io/owner": "agt-0123456789abcdef0123456789abcdef"
    },
    "finalizers": [
      "resources-finalizer.argocd.argoproj.io",
      "post-delete-finalizer.argocd.argoproj.io",
      "post-delete-finalizer.argocd.argoproj.io/cleanup"
    ]
  },
  "spec": {
    "project": "default",
    "source": {
      "repoURL": "http://gitlab.gitlab.svc/root/a2p.git",
      "targetRevision": "main",
      "path": "platform/attachment",
      "helm": {
        "valuesObject": {
          "name": "orders-team-a",
          "owner": "agt-0123456789abcdef0123456789abcdef",
          "serviceKind": "redis",
          "service": "orders",
          "serviceNamespace": "a2p-redis-orders",
          "namespace": "team-a",
          "alias": "cache",
          "rotation": 1
        }
      }
    },
    "destination": {
      "server": "https://kubernetes.default.svc"
    },
    "syncPolicy": {
      "automated": {
        "prune": true,
        "selfHeal": true
      },
      "retry": {
        "limit": 5,
        "backoff": {
          "duration": "10s",
          "factor": 2,
          "maxDuration": "1m"
        }
      }
    }
  }
}
`

// The file of an attachment: an Application of the chart platform/attachment with the eight
// values, the owner as an annotation, the three finalizers and the synchronization policy of
// a cache with five retries. Reading it back compares all of it, and it has no credential.
func TestAttachmentFile(t *testing.T) {
	k := kind("attachment")
	const owner = "agt-0123456789abcdef0123456789abcdef"
	if path := k.Path("x"); path != "platform/a2p-attachments/x.json" {
		t.Errorf("the file of a2p-att-x is %s", path)
	}
	content, err := k.Render("orders-team-a", owner, attached)
	if err != nil || string(content) != attachmentFile {
		t.Fatalf("the file of attachment.orders-team-a: %v\n%s", err, content)
	}
	if strings.Contains(string(content), "password") || strings.Contains(string(content), "memoryMiB") {
		t.Errorf("the file names a password, or has a value of a service: %s", content)
	}
	if got, p, err := k.Parse("orders-team-a", content); err != nil || got != owner || !reflect.DeepEqual(p, attached) {
		t.Errorf("read back: %q, %v, %v", got, p, err)
	}
	// The page beside the files shows this one: what the chart was tried with is what a2p writes.
	page, err := os.ReadFile("../../../platform/a2p-attachments/README.md")
	if _, shown, _ := strings.Cut(string(page), "```json\n"); err != nil || !strings.HasPrefix(shown, strings.TrimSuffix(attachmentFile, "\n")+"\n```") {
		t.Errorf("platform/a2p-attachments/README.md does not show the file a2p writes: %v", err)
	}
	// The owner of main may go beyond a range.
	beyond := strings.Replace(attachmentFile, `"rotation": 1`, `"rotation": 2000000`, 1)
	if _, p, err := k.Parse("orders-team-a", []byte(beyond)); err != nil || p["rotation"] != 2000000 {
		t.Errorf("a file beyond the range of rotation: %v, %v", p, err)
	}
	for name, edit := range map[string][2]string{
		"no finalizer of the job that drops the user":    {`      "post-delete-finalizer.argocd.argoproj.io",` + "\n", ``},
		"no finalizer of the cleanup":                    {`,` + "\n" + `      "post-delete-finalizer.argocd.argoproj.io/cleanup"`, ``},
		"no finalizer of the resources":                  {`      "resources-finalizer.argocd.argoproj.io",` + "\n", ``},
		"the retries of a2p-caches":                      {`"limit": 5`, `"limit": 20`},
		"another wait":                                   {`"duration": "10s"`, `"duration": "1s"`},
		"no retry":                                       {`,` + "\n" + `      "retry": {` + "\n" + `        "limit": 5,` + "\n" + `        "backoff": {` + "\n" + `          "duration": "10s",` + "\n" + `          "factor": 2,` + "\n" + `          "maxDuration": "1m"` + "\n" + `        }` + "\n" + `      }`, ``},
		"no pruning":                                     {`"prune": true`, `"prune": false`},
		"the namespace of another service":               {`"serviceNamespace": "a2p-redis-orders"`, `"serviceNamespace": "a2p-redis-other"`},
		"a kind that cannot be attached":                 {`"serviceKind": "redis"`, `"serviceKind": "cache"`},
		"a kind that a2p does not have":                  {`"serviceKind": "redis"`, `"serviceKind": "nosuchkind"`},
		"the kind of another service":                    {`"serviceKind": "redis"`, `"serviceKind": "postgresql"`},
		"a service that is an id":                        {`"service": "orders"`, `"service": "redis.orders"`},
		"a namespace that cannot be":                     {`"namespace": "team-a"`, `"namespace": "kube-system/x"`},
		"an alias that cannot be":                        {`"alias": "cache"`, `"alias": "Cache"`},
		"an alias of 21 characters":                      {`"alias": "cache"`, `"alias": "a23456789012345678901"`},
		"a rotation that is a string":                    {`"rotation": 1`, `"rotation": "1"`},
		"no rotation":                                    {`,` + "\n" + `          "rotation": 1`, ``},
		"another name":                                   {`"name": "orders-team-a"`, `"name": "other"`},
		"another owner among the values":                 {`"owner": "agt-0123456789abcdef0123456789abcdef"`, `"owner": "agt-00000000000000000000000000000000"`},
		"another chart":                                  {`"path": "platform/attachment"`, `"path": "platform/redis"`},
		"a password among the values":                    {`"rotation": 1`, `"rotation": 1, "password": "x"`},
		"a value of a service":                           {`"rotation": 1`, `"rotation": 1, "memoryMiB": 64`},
		"the Application of a redis":                     {`"a2p-att-orders-team-a"`, `"a2p-redis-orders-team-a"`},
		"a parameter of the chart beside the values":     {`"helm": {`, `"helm": {"parameters": [{"name": "rotation", "value": "2"}],`},
		"an option of the synchronization added by hand": {`"automated": {`, `"syncOptions": ["Replace=true"], "automated": {`},
	} {
		changed := strings.Replace(attachmentFile, edit[0], edit[1], 1)
		if _, _, err := k.Parse("orders-team-a", []byte(changed)); err == nil || changed == attachmentFile {
			t.Errorf("a file with %s was read:\n%s", name, changed)
		}
	}
	// The file of a service has one finalizer and no retry, as before.
	if content, _ := kind("redis").Render("x", "alice", capacity.Parameters{"plan": "small"}); strings.Contains(string(content), "retry") || strings.Contains(string(content), "post-delete") {
		t.Errorf("the file of a redis: %s", content)
	}
}

// The connection of an attachment names the Secret and its keys, and no value. It is made
// from the namespace and the alias alone: a rotation changes nothing of it.
func TestAttachmentConnection(t *testing.T) {
	k := kind("attachment")
	got, _ := json.Marshal(k.Connection("orders-team-a", attached))
	if string(got) != `{"interface":"redis","secret":{"namespace":"a2p-ns-team-a","name":"a2p-att-cache","keys":["host","port","username","password","url","rotation"]}}` {
		t.Errorf("the connection of an attachment: %s", got)
	}
	rotated := capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 7}
	if after, _ := json.Marshal(k.Connection("orders-team-a", rotated)); string(after) != string(got) {
		t.Errorf("after a rotation: %s", after)
	}
	if c := k.Connection("orders-team-a", nil); c != nil {
		t.Errorf("without parameters: %v", c)
	}
}
