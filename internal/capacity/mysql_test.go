package capacity

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The file of the mysql orders of the plan small, to the letter (capacity-mysql,
// "File of a mysql"): the chart platform/mysql gets these six values and no other.
const mysqlFile = `{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "a2p-mysql-orders",
    "namespace": "argocd",
    "annotations": {
      "a2p.chussenot.github.io/owner": "alice"
    },
    "finalizers": [
      "resources-finalizer.argocd.argoproj.io"
    ]
  },
  "spec": {
    "project": "default",
    "source": {
      "repoURL": "http://gitlab.gitlab.svc/root/a2p.git",
      "targetRevision": "main",
      "path": "platform/mysql",
      "helm": {
        "valuesObject": {
          "name": "orders",
          "owner": "alice",
          "plan": "small",
          "memoryMiB": 512,
          "storageMiB": 2048,
          "maxConnections": 30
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
      }
    }
  }
}
`

// The kind mysql: of 2026-12-25, with one parameter, its plan, whose three numbers the
// file states. Reading a file compares all of them.
func TestMysql(t *testing.T) {
	k := Lookup("mysql")
	if k == nil || k.Since != "2026-12-25" || k.In("2026-12-24") || k.Provisioner != "argocd" || k.Executes != "argocd" || k.Provides != "argocd" ||
		!reflect.DeepEqual(k.Parameters, []Parameter{planParameter(mysqlPlans)}) {
		t.Fatalf("the kind mysql: %+v", k)
	}
	if k.ResourceName("orders") != "a2p-mysql-orders" || k.Path("orders") != "platform/a2p-mysql/orders.json" || k.Directory() != "platform/a2p-mysql" {
		t.Errorf("a2p-mysql-orders is %s, in %s", k.ResourceName("orders"), k.Path("orders"))
	}
	plan := k.Parameters[0]
	want := Parameter{Name: "plan", Type: "string", Required: true, Minimum: 5, Maximum: 6, Values: []string{"small", "medium"}, Immutable: true, Description: plan.Description}
	if !reflect.DeepEqual(plan, want) {
		t.Errorf("the plans of mysql: %+v", plan)
	}
	for _, said := range []string{
		"small has 512 MiB of memory, 2048 MiB of storage and 30 connections",
		"medium has 1536 MiB of memory, 8192 MiB of storage and 100 connections",
		"No plan has backups or a second pod",
	} {
		if !strings.Contains(plan.Description, said) {
			t.Errorf("the description of the plan does not say that %s: %s", said, plan.Description)
		}
	}
	for body, want := range map[string]string{`{"plan": "large"}`: "small, medium", `{}`: "required", `{"plan": 512}`: "must be a string"} {
		p, problems := k.Check(raw(t, body))
		if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, want) {
			t.Errorf("%s: %v, %v", body, p, problems)
		}
	}
	for _, setting := range []string{"memory_mib", "storage_mib", "max_connections", "maxConnections"} {
		if _, problems := k.Check(raw(t, `{"plan": "small", "`+setting+`": 64}`)); len(problems) != 1 || problems[0].Path != "$.parameters."+setting {
			t.Errorf("a setting of the plan as a parameter: %v", problems)
		}
	}

	content, err := k.Render("orders", "alice", Parameters{"plan": "small"})
	if err != nil || string(content) != mysqlFile {
		t.Errorf("the file of a mysql: %v\n%s", err, content)
	}
	for plan, numbers := range map[string][3]string{
		"small":  {`"memoryMiB": 512`, `"storageMiB": 2048`, `"maxConnections": 30`},
		"medium": {`"memoryMiB": 1536`, `"storageMiB": 8192`, `"maxConnections": 100`},
	} {
		p := Parameters{"plan": plan}
		content, err := k.Render("orders", "alice", p)
		for _, said := range append(numbers[:], `"plan": "`+plan+`"`) {
			if err != nil || !strings.Contains(string(content), said) {
				t.Errorf("the file of the plan %s has no %s: %v\n%s", plan, said, err, content)
			}
		}
		if owner, got, err := k.Parse("orders", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
			t.Errorf("read back: %q, %v, %v", owner, got, err)
		}
	}
	for name, edit := range map[string][2]string{
		"the memory of another plan":      {`"memoryMiB": 512`, `"memoryMiB": 1536`},
		"another storage":                 {`"storageMiB": 2048`, `"storageMiB": 2049`},
		"the connections of another plan": {`"maxConnections": 30`, `"maxConnections": 100`},
		"no connections":                  {`,` + "\n" + `          "maxConnections": 30`, ``},
		"a plan that is not listed":       {`"plan": "small"`, `"plan": "large"`},
		"no plan":                         {`"plan": "small",`, ``},
		"another name":                    {`"name": "orders"`, `"name": "other"`},
		"another owner among the values":  {`"owner": "alice",`, `"owner": "bob",`},
		"the chart of a redis":            {`"path": "platform/mysql"`, `"path": "platform/redis"`},
		"a value more":                    {`"plan": "small"`, `"plan": "small", "image": "other"`},
		"no finalizer":                    {`"resources-finalizer.argocd.argoproj.io"`, ``},
		"an Application of a redis":       {`"a2p-mysql-orders"`, `"a2p-redis-orders"`},
		"a password among the values":     {`"plan": "small"`, `"plan": "small", "password": "x"`},
		"the finalizers of an attachment": {`"resources-finalizer.argocd.argoproj.io"`, `"resources-finalizer.argocd.argoproj.io", "post-delete-finalizer.argocd.argoproj.io"`},
		"a retry":                         {`"selfHeal": true` + "\n      }", `"selfHeal": true` + "\n      }" + `, "retry": {"limit": 5}`},
	} {
		changed := strings.Replace(mysqlFile, edit[0], edit[1], 1)
		if _, _, err := k.Parse("orders", []byte(changed)); err == nil || changed == mysqlFile {
			t.Errorf("a file with %s was read:\n%s", name, changed)
		}
	}
	// The file of a redis is not one of a mysql, and the reverse: each kind reads its own.
	redisFile, _ := redis.Render("orders", "alice", Parameters{"plan": "small"})
	if _, _, err := k.Parse("orders", redisFile); err == nil {
		t.Error("the file of a redis was read as a mysql")
	}
	if _, _, err := redis.Parse("orders", []byte(mysqlFile)); err == nil {
		t.Error("the file of a mysql was read as a redis")
	}
	if strings.Contains(string(redisFile), "maxConnections") {
		t.Errorf("the file of a redis states connections: %s", redisFile)
	}

	problems := k.ChangesImmutable(Parameters{"plan": "small"}, Parameters{"plan": "medium"})
	if len(problems) != 1 || problems[0].Path != "$.parameters.plan" || !strings.Contains(problems[0].Content, "plan cannot be changed") {
		t.Errorf("a change of plan: %v", problems)
	}
}

// The connection of a mysql is where it listens, made from its name alone, and no credential.
func TestMysqlConnection(t *testing.T) {
	k := Lookup("mysql")
	got, _ := json.Marshal(k.Connection("orders", Parameters{"plan": "small"}))
	if string(got) != `{"host":"mysql.a2p-mysql-orders.svc","port":3306}` {
		t.Errorf("the connection of mysql.orders: %s", got)
	}
	if without, _ := json.Marshal(k.Connection("orders", nil)); string(without) != string(got) {
		t.Errorf("without parameters: %s", without)
	}
}

// What the description of a mysql must state (capacity-mysql, "Stated limits of a mysql",
// "What an agent must know of a mysql" and "Memory and storage of a mysql"), and what the
// merge request of its release says is lost ("End of a release of a mysql").
func TestMysqlSaysItsLimits(t *testing.T) {
	k := Lookup("mysql")
	for _, limit := range []string{
		"very pod of the cluster can reach its port",
		"a2p does not encrypt the connection",
		"the password is the only protection",
		"one pod with one volume and no backup",
		"a full volume stops the service until an operator enlarges or empties it",
		"shows as reconciling until it starts or the mysql is released",
		"The name of an attachment to it has 28 characters at most",
		"defined through an attachment fails after the release of that attachment until it is made again",
		"A client that refuses TLS must ask for the server's public key",
	} {
		if !strings.Contains(k.Description, limit) {
			t.Errorf("the description does not say that %s: %s", limit, k.Description)
		}
	}
	if !strings.Contains(k.Description, "mysql.a2p-mysql-NAME.svc:3306") || !strings.Contains(k.Description, "one database, app") {
		t.Errorf("where it is, and what it has: %s", k.Description)
	}
	release := record()
	release.Capacity, release.Kind, release.Name, release.Action, release.Parameters = "mysql.orders", "mysql", "orders", Release, nil
	description := release.Description()
	for _, lost := range []string{"**Merging destroys the mysql", "its database, its volume and its accounts", "nothing of them can be restored"} {
		if !strings.Contains(description, lost) {
			t.Errorf("the merge request of a release does not say %q: %s", lost, description)
		}
	}
	if got, ok := ParseDescription(description); !ok || !reflect.DeepEqual(got, release) {
		t.Errorf("the record of the release: %+v, %v", got, ok)
	}
}

// An attachment can name a mysql (capacity-mysql, "Attachment to a mysql"): its
// file is that of an attachment to a redis but for the kind and the namespace of its service,
// and its connection names the keys of the Secret, which has the database beside those of a redis.
func TestAttachmentToAMysql(t *testing.T) {
	k := Lookup("mysql")
	if !k.Attachable || !strings.Contains(k.Description, "request an attachment to use it") {
		t.Errorf("mysql is not attachable, or does not say how it is used: %s", k.Description)
	}
	asked := raw(t, `{"service": "mysql.orders", "namespace": "team-a", "alias": "db", "rotation": 1}`)
	p, problems := Attachment.Check(asked)
	if len(problems) != 0 {
		t.Fatalf("an attachment to a mysql: %v", problems)
	}
	if got, want := Attachment.References(p), []Reference{{"service", k, "orders"}, {"namespace", namespace, "team-a"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("it names %+v", got)
	}
	// The name that the service uses itself is a name like another: the user is att_root.
	content, err := Attachment.Render("root", "alice", p)
	toRedis, _ := Attachment.Render("root", "alice", Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "db", "rotation": 1})
	want := strings.NewReplacer(`"serviceKind": "redis"`, `"serviceKind": "mysql"`, `"serviceNamespace": "a2p-redis-orders"`, `"serviceNamespace": "a2p-mysql-orders"`).Replace(string(toRedis))
	if err != nil || string(content) != want || !strings.Contains(want, `"serviceNamespace": "a2p-mysql-orders"`) || !strings.Contains(want, `"name": "root"`) {
		t.Errorf("the file of an attachment to a mysql: %v\n%s", err, content)
	}
	if owner, got, err := Attachment.Parse("root", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
		t.Errorf("read back: %q, %v, %v", owner, got, err)
	}
	for name, edit := range map[string][2]string{
		"the namespace of a redis": {`"serviceNamespace": "a2p-mysql-orders"`, `"serviceNamespace": "a2p-redis-orders"`},
		"the kind redis":           {`"serviceKind": "mysql"`, `"serviceKind": "redis"`},
		"a database":               {`"rotation": 1`, `"rotation": 1, "database": "root"`},
	} {
		changed := strings.Replace(string(content), edit[0], edit[1], 1)
		if _, _, err := Attachment.Parse("root", []byte(changed)); err == nil || changed == string(content) {
			t.Errorf("a file with %s was read:\n%s", name, changed)
		}
	}
	got, _ := json.Marshal(Attachment.Connection("root", p))
	if string(got) != `{"secret":{"namespace":"a2p-ns-team-a","name":"a2p-att-db","keys":["host","port","username","password","database","url","rotation"]}}` {
		t.Errorf("the connection of an attachment to a mysql: %s", got)
	}
	if !strings.Contains(Attachment.Description, "and database for a postgresql or a mysql") {
		t.Errorf("the kind attachment does not say what the Secret has for a mysql: %s", Attachment.Description)
	}
	if got := NamedBy("mysql", "orders"); !reflect.DeepEqual(got, Parameters{"service": "mysql.orders"}) {
		t.Errorf("what names a mysql: %v", got)
	}
}

// MySQL limits an account to 32 characters, so the name of an attachment to a mysql has 28 at
// most (capacity-mysql, "Attachment to a mysql"); that of an attachment to another service has 40.
func TestNameOfAnAttachmentToAMysql(t *testing.T) {
	long := strings.Repeat("a", 29)
	toMysql, toRedis := Parameters{"service": "mysql.orders", "namespace": "team-a"}, Parameters{"service": "redis.orders", "namespace": "team-a"}
	if problems := Attachment.CheckName(long, toMysql); len(problems) != 1 || problems[0].Path != "$.name" || !strings.Contains(problems[0].Content, "28") {
		t.Errorf("29 characters: %v", problems)
	}
	if problems := Attachment.CheckName(long[1:], toMysql); len(problems) != 0 {
		t.Errorf("28 characters: %v", problems)
	}
	if problems := Attachment.CheckName(strings.Repeat("a", 40), toRedis); len(problems) != 0 {
		t.Errorf("40 characters, for a redis: %v", problems)
	}
	if problems := Lookup("mysql").CheckName(strings.Repeat("a", 40), Parameters{"plan": "small"}); len(problems) != 0 {
		t.Errorf("the name of the mysql itself: %v", problems)
	}
}
