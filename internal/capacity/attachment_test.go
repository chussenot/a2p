package capacity

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

var attached = Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1}

// The kind attachment is in the table of kinds, with the checks of what it names: a request
// can name it, and a file of main is read as one.
func TestAttachmentIsInTheTable(t *testing.T) {
	k := Attachment
	if Lookup("attachment") != k || len(Kinds()) != 9 {
		t.Fatalf("the table lacks the kind attachment: %d kinds", len(Kinds()))
	}
	if k.Since != "2026-12-25" || k.In("2026-12-24") || k.Attachable {
		t.Errorf("the kind attachment: %+v", k)
	}
	if k.ResourceName("x") != "a2p-att-x" {
		t.Errorf("a2p-att-x is %s", k.ResourceName("x"))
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
	if p, problems := k.Check("", body(func(map[string]any) {})); len(problems) > 0 || !reflect.DeepEqual(p, attached) {
		t.Fatalf("%v, %v", p, problems)
	}
	for _, alias := range []string{"a", "c-1", "a2345678901234567890"} {
		if _, problems := k.Check("", body(func(p map[string]any) { p["alias"] = alias })); len(problems) > 0 {
			t.Errorf("the alias %q: %v", alias, problems)
		}
	}
	addLater(t) // attachable too
	if _, problems := k.Check("", body(func(p map[string]any) { p["service"] = "later.orders" })); len(problems) > 0 {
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
			p, problems := k.Check("", body(func(p map[string]any) {
				if p[name] = value; value == nil {
					delete(p, name)
				}
			}))
			if p != nil || len(problems) != 1 || problems[0].Path != "$.parameters."+name {
				t.Errorf("%s %#v: %v, %v", name, value, p, problems)
			}
		}
	}
	if _, problems := k.Check("", body(func(p map[string]any) { p["password"] = "x" })); len(problems) != 1 || problems[0].Path != "$.parameters.password" {
		t.Errorf("a parameter more: %v", problems)
	}
	if _, problems := k.Check("", body(func(p map[string]any) { p["service"], p["alias"] = "cache.orders", "Cache" })); len(problems) != 2 {
		t.Errorf("two faults are not both reported: %v", problems)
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
