package server

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/ucp"
)

// described is what GET /kinds says of the tests' kind to an agent, and of its two parameters.
func (w *world) described(agent string) (kind, plan, size map[string]any) {
	w.t.Helper()
	a := w.get(agent, "/v1/kinds")
	w.want(a, 200, "")
	for _, k := range a.body["kinds"].([]any) {
		if kind = k.(map[string]any); kind["kind"] == "later" {
			parameters := kind["parameters"].([]any)
			return kind, parameters[0].(map[string]any), parameters[1].(map[string]any)
		}
	}
	w.t.Fatalf("%s does not find the kind: %s", agent, a.raw)
	return nil, nil, nil
}

// In 2026-12-25 a kind says which values this agent may use, what a change cannot change and
// whether it can be attached. An answer of 2026-12-24 has none of these members.
func TestWhatAKindSays(t *testing.T) {
	later := addLater(t, ucp.Version20261225)
	declare(t, "2026-12-24", "2026-12-25")
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"later":{"values":{"plan":["tiny"]}}}}`)
	w.policy("bob", `{"kinds":{"later":{}}}`)

	kind, plan, size := w.described("alice")
	if kind["attachable"] != true || plan["immutable"] != true || !reflect.DeepEqual(plan["values"], []any{"tiny"}) || plan["minimum"] != 4.0 || plan["maximum"] != 5.0 {
		t.Errorf("for an agent whose policy lists one plan: %v", kind)
	}
	for _, member := range []string{"values", "immutable"} {
		if _, present := size[member]; present {
			t.Errorf("a parameter without listed values, which can be changed, has %s: %v", member, size)
		}
	}
	if _, plan, _ := w.described("bob"); !reflect.DeepEqual(plan["values"], []any{"tiny", "large"}) {
		t.Errorf("for an agent whose policy lists no plan: %v", plan)
	}
	if a := w.get("alice", "/v1/kinds"); strings.Contains(a.raw, "large") {
		t.Errorf("a value that the policy does not allow is announced: %s", a.raw)
	}

	// Were the kind of the first version, a client of that version would see it, without the
	// members that it does not know.
	later.Since = ucp.Version20261224
	declare(t, "2026-12-24")
	w.server = w.start()
	kind, plan, _ = w.described("alice")
	for _, member := range []string{"attachable", "values", "immutable"} {
		if strings.Contains(w.get("alice", "/v1/kinds").raw, member) {
			t.Errorf("an answer of 2026-12-24 has %s: %v", member, kind)
		}
	}
	if plan["minimum"] != 4.0 || plan["maximum"] != 5.0 {
		t.Errorf("the lengths of a string in 2026-12-24: %v", plan)
	}
}

// A value that the kind lists and the policy does not is limit_exceeded, with the allowed
// ones; one that the kind does not list is invalid_parameters; without a list in the policy,
// every value of the kind is allowed.
func TestAllowedValues(t *testing.T) {
	addLater(t, ucp.Version20261225)
	declare(t, "2026-12-24", "2026-12-25")
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"later":{"values":{"plan":["tiny"]}}}}`)
	w.policy("bob", `{"kinds":{"later":{}}}`)
	request := func(agent, name, plan string, k int) reply {
		return w.send(agent, http.MethodPost, capacities, `{"kind":"later","name":"`+name+`","parameters":{"plan":"`+plan+`","size":1}}`, k)
	}

	refused := request("alice", "x", "large", 1)
	w.want(refused, 200, "limit_exceeded")
	if m := refused.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "tiny") || strings.Contains(m["content"].(string), "large") {
		t.Errorf("a plan that the policy does not allow: %s", refused.raw)
	}
	unknown := request("alice", "x", "huge", 1)
	w.want(unknown, 200, "invalid_parameters")
	if m := unknown.message(); m["path"] != "$.parameters.plan" || !strings.Contains(m["content"].(string), "tiny, large") {
		t.Errorf("a plan that the kind does not list: %s", unknown.raw)
	}
	w.wantWrites(0)
	w.want(request("bob", "y", "large", 1), 202, "")
	w.want(request("alice", "x", "tiny", 1), 202, "")
}

// A change of an immutable parameter is invalid_parameters at that parameter, once the policy
// allowed the new value: the policy is checked first, as for every change.
func TestImmutableParameter(t *testing.T) {
	addLater(t, ucp.Version20261225)
	declare(t, "2026-12-24", "2026-12-25")
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"later":{"values":{"plan":["tiny"]}}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, createLater, 1), 202, "")
	w.gitlab.merge(1)
	w.follow()
	writes := w.writes()
	change := func(plan string, size, k int) reply {
		return w.send("alice", http.MethodPut, laterX, `{"parameters":{"plan":"`+plan+`","size":`+string(rune('0'+size))+`}}`, k)
	}

	w.want(change("large", 2, 2), 200, "limit_exceeded")

	// A policy whose values alone change is another policy.
	w.policy("alice", `{"kinds":{"later":{}}}`)
	immutable := change("large", 2, 2)
	w.want(immutable, 200, "invalid_parameters")
	if len(immutable.body["messages"].([]any)) != 1 || immutable.message()["path"] != "$.parameters.plan" {
		t.Errorf("another plan: %s", immutable.raw)
	}
	w.want(change("tiny", 1, 2), 200, "no_change")
	w.wantWrites(writes)

	accepted := change("tiny", 2, 2)
	w.want(accepted, 202, "")
	if accepted.body["receipt"].(map[string]any)["action"] != "change" {
		t.Errorf("another size: %s", accepted.raw)
	}
}
