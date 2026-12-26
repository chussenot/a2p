package capacity

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

var attached = Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1}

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

// The kind attachment is in the table of kinds, with the checks of what it names: a request
// can name it, and a file of main is read as one.
func TestAttachmentIsInTheTable(t *testing.T) {
	k := Attachment
	if Lookup("attachment") != k || len(Kinds()) != 7 {
		t.Fatalf("the table lacks the kind attachment: %d kinds", len(Kinds()))
	}
	if k.Since != "2026-12-25" || k.In("2026-12-24") || k.Attachable ||
		k.Provisioner != "argocd" || k.Executes != "argocd" || k.Provides != "argocd" {
		t.Errorf("the kind attachment: %+v", k)
	}
	if k.ResourceName("x") != "a2p-att-x" || k.Path("x") != "platform/a2p-attachments/x.json" {
		t.Errorf("a2p-att-x is %s, in %s", k.ResourceName("x"), k.Path("x"))
	}
	if found, name := ParseID("attachment.x"); found != k || name != "x" {
		t.Error("no Capacity can have the id attachment.x")
	}
}

// An attachment names two Capacities, its service before its namespace; no other kind names
// any. What names a Capacity is the parameter that an attachment to it has.
func TestReferences(t *testing.T) {
	want := []Reference{{"service", redis, "orders"}, {"namespace", namespace, "team-a"}}
	if got := Attachment.References(attached); !reflect.DeepEqual(got, want) {
		t.Errorf("an attachment names %+v", got)
	}
	for _, k := range Kinds() {
		if k != Attachment && k.References(attached) != nil {
			t.Errorf("a %s names Capacities", k.Name)
		}
	}
	if got := NamedBy("redis", "orders"); !reflect.DeepEqual(got, Parameters{"service": "redis.orders"}) {
		t.Errorf("what names a redis: %v", got)
	}
	if got := NamedBy("namespace", "team-a"); !reflect.DeepEqual(got, Parameters{"namespace": "team-a"}) {
		t.Errorf("what names a namespace: %v", got)
	}
}

// Four required parameters: the id of a Capacity of an attachable kind, the name of a
// namespace, an alias, and a rotation from 1 to 1000000. The three first are immutable.
func TestAttachmentParameters(t *testing.T) {
	k := Attachment
	described := map[string]Parameter{}
	for _, p := range k.Parameters {
		described[p.Name] = p
		if !p.Required || p.Immutable != (p.Name != "rotation") || len(p.Values) != 0 || p.Description == "" {
			t.Errorf("the parameter %s: %+v", p.Name, p)
		}
	}
	for name, want := range map[string][3]any{
		"service": {"string", 3, 64}, "namespace": {"string", 1, 40}, "alias": {"string", 1, 20}, "rotation": {"integer", 1, 1000000},
	} {
		if p := described[name]; p.Type != want[0] || p.Minimum != want[1] || p.Maximum != want[2] {
			t.Errorf("the parameter %s: %+v", name, p)
		}
	}
	if len(k.Parameters) != 4 {
		t.Errorf("%d parameters", len(k.Parameters))
	}
	shown, _ := json.Marshal(k.Parameters)
	if strings.Contains(string(shown), "rising") || strings.Contains(string(shown), "valid") {
		t.Errorf("GET /kinds would have a member that no schema has: %s", shown)
	}

	body := func(edit func(p map[string]any)) map[string]json.RawMessage {
		p := map[string]any{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1}
		edit(p)
		content, _ := json.Marshal(p)
		return raw(t, string(content))
	}
	if p, problems := k.Check(body(func(map[string]any) {})); len(problems) > 0 || !reflect.DeepEqual(p, attached) {
		t.Fatalf("%v, %v", p, problems)
	}
	for _, alias := range []string{"a", "c-1", "a2345678901234567890"} {
		if _, problems := k.Check(body(func(p map[string]any) { p["alias"] = alias })); len(problems) > 0 {
			t.Errorf("the alias %q: %v", alias, problems)
		}
	}
	addLater(t) // attachable too
	if _, problems := k.Check(body(func(p map[string]any) { p["service"] = "later.orders" })); len(problems) > 0 {
		t.Errorf("a service of another attachable kind: %v", problems)
	}
	for name, values := range map[string][]any{
		// A kind that cannot be attached, an attachment, something that is no id, a kind a2p does not have.
		"service":   {"cache.orders", "namespace.team-a", "attachment.x", "orders", "redis.", "redis.Orders", "redis.a.b", "nosuchkind.orders", "", 5, nil},
		"namespace": {"Team", "team_a", "-a", "", strings.Repeat("a", 41), 5, nil},
		"alias":     {"Cache", "", "a23456789012345678901", "cache-", "1cache", "ca.che", "ca che", 5, nil},
		"rotation":  {0, -1, 1000001, "1", nil},
	} {
		for _, value := range values {
			p, problems := k.Check(body(func(p map[string]any) {
				if p[name] = value; value == nil {
					delete(p, name)
				}
			}))
			if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters."+name {
				t.Errorf("%s %#v: %v, %v", name, value, p, problems)
			}
		}
	}
	if _, problems := k.Check(body(func(p map[string]any) { p["password"] = "x" })); len(problems) != 1 || problems[0].Path != "$.parameters.password" {
		t.Errorf("a parameter more: %v", problems)
	}
	if _, problems := k.Check(body(func(p map[string]any) { p["service"], p["alias"] = "cache.orders", "Cache" })); len(problems) != 2 {
		t.Errorf("two faults are not both reported: %v", problems)
	}
}

// The file of an attachment: an Application of the chart platform/attachment with the eight
// values, the owner as an annotation, the three finalizers and the synchronization policy of
// a cache with five retries. Reading it back compares all of it, and it has no credential.
func TestAttachmentFile(t *testing.T) {
	k := Attachment
	const owner = "agt-0123456789abcdef0123456789abcdef"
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
	page, err := os.ReadFile("../../platform/a2p-attachments/README.md")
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
	if content, _ := redis.Render("x", "alice", Parameters{"plan": "small"}); strings.Contains(string(content), "retry") || strings.Contains(string(content), "post-delete") {
		t.Errorf("the file of a redis: %s", content)
	}
}

// The connection of an attachment names the Secret and its keys, and no value. It is made
// from the namespace and the alias alone: a rotation changes nothing of it.
func TestAttachmentConnection(t *testing.T) {
	k := Attachment
	got, _ := json.Marshal(k.Connection("orders-team-a", attached))
	if string(got) != `{"secret":{"namespace":"a2p-ns-team-a","name":"a2p-att-cache","keys":["host","port","username","password","url","rotation"]}}` {
		t.Errorf("the connection of an attachment: %s", got)
	}
	rotated := Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 7}
	if after, _ := json.Marshal(k.Connection("orders-team-a", rotated)); string(after) != string(got) {
		t.Errorf("after a rotation: %s", after)
	}
	if c := k.Connection("orders-team-a", nil); c != nil {
		t.Errorf("without parameters: %v", c)
	}
}

// A rotation only goes up. A lower one is reported at rotation, together with every immutable
// parameter that the change would change; an equal one is no fault of its own.
func TestRotationOnlyGoesUp(t *testing.T) {
	k := Attachment
	main := Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 2}
	change := func(edit func(Parameters)) []string {
		asked := Parameters{}
		for name, value := range main {
			asked[name] = value
		}
		edit(asked)
		var paths []string
		for _, problem := range k.ChangesImmutable(main, asked) {
			paths = append(paths, strings.TrimPrefix(problem.Path, "$.parameters."))
		}
		return paths
	}
	for name, tt := range map[string]struct {
		edit func(Parameters)
		want []string
	}{
		"greater":                       {func(p Parameters) { p["rotation"] = 3 }, nil},
		"much greater":                  {func(p Parameters) { p["rotation"] = 1000000 }, nil},
		"equal":                         {func(Parameters) {}, nil},
		"lower":                         {func(p Parameters) { p["rotation"] = 1 }, []string{"rotation"}},
		"lower, with another alias":     {func(p Parameters) { p["rotation"], p["alias"] = 1, "other" }, []string{"alias", "rotation"}},
		"equal, with another alias":     {func(p Parameters) { p["alias"] = "other" }, []string{"alias"}},
		"greater, with another alias":   {func(p Parameters) { p["rotation"], p["alias"] = 3, "other" }, []string{"alias"}},
		"greater, with another service": {func(p Parameters) { p["rotation"], p["service"] = 3, "redis.other" }, []string{"service"}},
		"lower, with everything changed": {func(p Parameters) {
			p["rotation"], p["service"], p["namespace"], p["alias"] = 1, "redis.other", "team-b", "other"
		}, []string{"service", "namespace", "alias", "rotation"}},
	} {
		if got := change(tt.edit); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	problems := k.ChangesImmutable(main, Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1})
	if len(problems) != 1 || !strings.Contains(problems[0].Content, "only goes up") || !strings.Contains(problems[0].Content, "2") {
		t.Errorf("the message of a rotation that goes down: %v", problems)
	}
	// A number of another kind may go down.
	if got := namespace.ChangesImmutable(Parameters{"pods": 2}, Parameters{"pods": 1}); len(got) != 0 {
		t.Errorf("fewer pods: %v", got)
	}
}

// A policy can limit the rotation, as any number. It cannot list values for it, or for a
// parameter of an attachment: none has listed values.
func TestPolicyOfAnAttachment(t *testing.T) {
	if _, err := ParsePolicy([]byte(`{"kinds": {"attachment": {}}}`)); err != nil {
		t.Fatalf("a policy cannot name the kind, which is in the table: %v", err)
	}
	k := Attachment
	p, err := ParsePolicy([]byte(`{"kinds": {"attachment": {"max": {"rotation": 10}}, "redis": {}, "namespace": {}}}`))
	if err != nil || p.Kinds["attachment"].Max["rotation"] != 10 {
		t.Fatalf("policy = %+v, %v", p, err)
	}
	if over := k.OverLimit(Parameters{"rotation": 11}, p.Kinds["attachment"].Max); len(over) != 1 || over[0].Path != "$.parameters.rotation" {
		t.Errorf("a rotation above the limit of the policy: %v", over)
	}
	for content, want := range map[string]string{
		`{"kinds": {"attachment": {"values": {"rotation": ["1"]}}}}`:           `no listed values for "rotation"`,
		`{"kinds": {"attachment": {"values": {"rotation": [1]}}}}`:             "rotation",
		`{"kinds": {"attachment": {"values": {"alias": ["cache"]}}}}`:          `no listed values for "alias"`,
		`{"kinds": {"attachment": {"values": {"service": ["redis.orders"]}}}}`: `no listed values for "service"`,
		`{"kinds": {"attachment": {"max": {"alias": 5}}}}`:                     "alias",
		`{"kinds": {"attachment": {"max": {"rotation": 0}}}}`:                  "below its minimum",
	} {
		if _, err := ParsePolicy([]byte(content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", content, err, want)
		}
	}
}

// What an agent and a reviewer are told: where the credential is and what its user is, that
// a2p does not read it, what a rotation does, and what the merge request of a release ends.
func TestAttachmentSaysWhatItIs(t *testing.T) {
	k := Attachment
	for _, said := range []string{
		"the Secret a2p-att-ALIAS of the namespace a2p-ns-NAMESPACE", "host, port, username, password, url and rotation", "The user is att_NAME",
		"a2p never reads it", "the former one is refused at once", "a pod that read the Secret at its start must start again",
		"its service and its namespace cannot be released",
	} {
		if !strings.Contains(k.Description, said) {
			t.Errorf("the description does not say %q: %s", said, k.Description)
		}
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "attachment.orders-team-a", "attachment", "orders-team-a", Release, nil
	description := release.Description()
	for _, lost := range []string{"**Merging destroys the user and the password of the attachment", "the credential stops working", "the pods that use it will fail", "The data of the service stays.**"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
	created := record()
	created.Capacity, created.Kind, created.Name, created.Parameters = "attachment.orders-team-a", "attachment", "orders-team-a", attached
	if got, ok := ParseCommitMessage(created.CommitMessage()); !ok || !reflect.DeepEqual(got, created) {
		t.Errorf("the record of a creation: %+v, %v", got, ok)
	}
}
