package argocd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
)

// The kind redis: of 2026-12-25, attachable, with one parameter, its plan, whose settings the
// file states. Reading a file compares all of them.
func TestRedis(t *testing.T) {
	k := kind("redis")
	if k.Kind == nil || k.Since != "2026-12-25" || k.ConnectsBy != "attachment" || len(k.Parameters) != 1 {
		t.Fatalf("the kind redis: %+v", k)
	}
	if k.ResourceName("orders") != "a2p-redis-orders" || k.Path("orders") != "platform/a2p-redis/orders.json" {
		t.Errorf("a2p-redis-orders is %s, in %s", k.ResourceName("orders"), k.Path("orders"))
	}
	for body, want := range map[string]string{`{"plan": "large"}`: "small, medium", `{}`: "required", `{"plan": 64}`: "must be a string"} {
		p, problems := k.Check("", raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, want) {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	if _, problems := k.Check("", raw(t, `{"plan": "small", "memory_mib": 64}`)); len(problems) != 1 || problems[0].Path != "$.parameters.memory_mib" {
		t.Errorf("a setting of the plan as a parameter: %v", problems)
	}

	for plan, numbers := range map[string][2]string{"small": {`"memoryMiB": 64`, `"storageMiB": 512`}, "medium": {`"memoryMiB": 256`, `"storageMiB": 2048`}} {
		p := capacity.Parameters{"plan": plan}
		content, err := k.Render("orders", "alice", p)
		if err != nil || !strings.Contains(string(content), numbers[0]) || !strings.Contains(string(content), numbers[1]) || !strings.Contains(string(content), `"plan": "`+plan+`"`) {
			t.Errorf("the file of the plan %s: %v\n%s", plan, err, content)
		}
		if owner, got, err := k.Parse("orders", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
			t.Errorf("read back: %q, %v, %v", owner, got, err)
		}
	}
	good, _ := k.Render("orders", "alice", capacity.Parameters{"plan": "small"})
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
	if content, _ := kind("cache").Render("x", "alice", capacity.Parameters{"memory_mib": 64}); strings.Contains(string(content), "plan") || strings.Contains(string(content), "storageMiB") {
		t.Errorf("the file of a cache: %s", content)
	}

	problems := k.ChangesImmutable(capacity.Parameters{"plan": "small"}, capacity.Parameters{"plan": "medium"})
	if len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, "plan cannot be changed") {
		t.Errorf("a change of plan: %v", problems)
	}
}

// A connection is a reference, made from the kind, the name and the parameters: the address of
// a service inside the cluster, and never a credential. Only a kind that can be attached has one.
func TestConnection(t *testing.T) {
	redis := kind("redis")
	got, _ := json.Marshal(redis.Connection("orders", capacity.Parameters{"plan": "small"}))
	if string(got) != `{"interface":"redis","attributes":{"host":"redis.a2p-redis-orders.svc","port":6379}}` {
		t.Errorf("the connection of redis.orders: %s", got)
	}
	if without, _ := json.Marshal(redis.Connection("orders", nil)); string(without) != string(got) {
		t.Errorf("without parameters: %s", without)
	}
	for name := range formats {
		k := kind(name)
		if c := k.Connection("orders", nil); (c != nil) != (k.ConnectsBy != "") {
			t.Errorf("%s, connected by %q, has the connection %v", k.Name, k.ConnectsBy, c)
		}
	}
}
