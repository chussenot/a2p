package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/ucp"
)

// system is a word that names a system. Only a message or a description, which are for people, and an address can
// have one in 2027-01-01, and the name of the kind gitlab-group.
var system = regexp.MustCompile(`(?i)argo|crossplane|terraform|kubernetes|gitlab|local`)

// systems are the places of an answer where a program would read the name of a system.
func systems(at string, v any) (found []string) {
	switch v := v.(type) {
	case map[string]any:
		for _, member := range slices.Sorted(maps.Keys(v)) {
			if system.MatchString(member) {
				found = append(found, at+"."+member)
			}
			if member != "message" && member != "description" && member != "url" {
				found = append(found, systems(at+"."+member, v[member])...)
			}
		}
	case []any:
		for _, element := range v {
			found = append(found, systems(at+"[]", element)...)
		}
	case string:
		if system.MatchString(strings.ReplaceAll(v, "gitlab-group", "")) {
			found = append(found, at+" = "+v)
		}
	}
	return found
}

// projected is what 2027-01-01 says, made from what 2026-12-25 says of the same thing: nothing but the design of
// the version, once more.
func projected(v any) any {
	switch v := v.(type) {
	case []any:
		all := make([]any, len(v))
		for i := range v {
			all[i] = projected(v[i])
		}
		return all
	case map[string]any:
		p := map[string]any{}
		for member, value := range v {
			switch {
			case member == "provisioner" || member == "resources" || member == "source" || member == "version":
			case member == "attachable":
				p["connects_by"] = "attachment"
			case value == "kubernetes_unavailable":
				p[member] = "provider_unavailable"
			default:
				p[member] = projected(value)
			}
		}
		return p
	}
	return v
}

// without takes members out of every object, and returns the former values.
func without(v any, members ...string) (taken []any) {
	switch v := v.(type) {
	case []any:
		for _, element := range v {
			taken = append(taken, without(element, members...)...)
		}
	case map[string]any:
		for _, member := range slices.Sorted(maps.Keys(v)) {
			if slices.Contains(members, member) {
				taken = append(taken, v[member])
				delete(v, member)
			} else {
				taken = append(taken, without(v[member], members...)...)
			}
		}
	}
	return taken
}

// Three agents whose profiles declare one version each read the same thing: the later answer is the former one
// without what names a system, with one form for a connection and for an execution.
func TestNeutralAnswers(t *testing.T) {
	w := newAttachmentWorld(t)
	servers := map[string]*Server{}
	for _, version := range ucp.Versions {
		declare(t, version)
		servers[version] = w.start()
		send(servers[version], requestOf("alice", http.MethodGet, "/v1/kinds", "", "")) // which reads the profile
	}
	read := func(version, path string) reply {
		t.Helper()
		a := send(servers[version], requestOf("alice", http.MethodGet, path, "", ""))
		w.want(a, 200, "")
		if versionOf(a) != version {
			t.Fatalf("%s is answered in %v", version, versionOf(a))
		}
		return a
	}
	compared := func(path string, own ...string) (taken, takenLater []any) {
		t.Helper()
		former, later := read(ucp.Version20261225, path), read(ucp.Version20270101, path)
		if found := systems("$", later.body); found != nil {
			t.Errorf("%s names a system in %v", path, found)
		}
		before, after := projected(former.body), projected(later.body)
		taken, takenLater = without(before, own...), without(after, own...)
		if !reflect.DeepEqual(before, after) {
			b, _ := json.Marshal(before)
			a, _ := json.Marshal(after)
			t.Errorf("%s says in 2026-12-25\n%s\nand in 2027-01-01\n%s", path, b, a)
		}
		return taken, takenLater
	}
	said := func(what any, want string) {
		t.Helper()
		if got, _ := json.Marshal(what); string(got) != want {
			t.Errorf("%s, want %s", got, want)
		}
	}

	// Kinds: the text of a kind and its parameter plan are of the version.
	_, _ = compared("/v1/kinds", "description", "plans")
	redis, plan := kindOf(read(ucp.Version20270101, "/v1/kinds"), "redis"), map[string]any{}
	for _, p := range redis["parameters"].([]any) {
		plan = p.(map[string]any)
	}
	said(plan["plans"], `[{"description":"64 MiB of memory and 512 MiB of storage","plan":"small"},{"description":"256 MiB of memory and 2048 MiB of storage","plan":"medium"}]`)
	said(plan["description"], `"The plan, which cannot be changed afterwards."`)
	if text := redis["description"].(string); !strings.HasSuffix(text, " Its connection has the interface redis and the attributes host and port.") {
		t.Errorf("the kind redis: %s", text)
	}
	if k := kindOf(read(ucp.Version20270101, "/v1/kinds"), "namespace"); k["connects_by"] != nil || strings.Contains(k["description"].(string), "Its connection") {
		t.Errorf("a namespace is used through %v: %s", k["connects_by"], k["description"])
	}

	// An attachment through its life, and its service, which nobody has looked at.
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	compared(capacities)
	former, later := compared(attachmentX, "connection")
	secret := `"secret":{"keys":["host","port","username","password","url","rotation"],"name":"a2p-att-cache","namespace":"a2p-ns-team-a"}`
	said(former, `[{`+secret+`}]`)
	said(later, `[{"interface":"redis",`+secret+`}]`)
	former, later = compared(redisOrders, "connection")
	said(former, `[{"host":"redis.a2p-redis-orders.svc","port":6379}]`)
	said(later, `[{"attributes":{"host":"redis.a2p-redis-orders.svc","port":6379},"interface":"redis"}]`)
	w.gitlab.merge(1)
	w.follow()
	w.attachmentsDelivered(2, "Synced")
	w.attached(attached{phase: "Succeeded"})
	w.attachment("ready observed")
	compared(attachmentX, "connection")
	former, later = compared(attachmentX+"/history", "execution")
	said(former, "null") // only a pipeline can be said
	said(later, `[{"id":"`+sha(2)+`"}]`)

	// A pipeline, and a cluster that does not answer.
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.observe()
	former, later = compared(teamA+"/history", "execution")
	if len(former) != 1 || len(later) != 1 {
		t.Fatalf("the executions by a pipeline are %v, and %v in 2027-01-01", former, later)
	}
	if id := later[0].(map[string]any)["id"]; id != jsonText(former[0].(map[string]any)["pipeline"]) {
		t.Errorf("the pipeline %v is the execution %v", former[0], later[0])
	}
	w.kube.fail(500)
	w.observe()
	if a := read(ucp.Version20270101, teamA); a.phase() != "unknown provider_unavailable" {
		t.Errorf("Kubernetes does not answer: %s", a.raw)
	}
	compared(teamA)
	compared(teamA+"/history", "execution")
	if a := read(ucp.Version20270101, teamA+"/history"); !strings.Contains(a.raw, "provider_unavailable") {
		t.Errorf("its history does not say why: %s", a.raw)
	}

	// The begin and the end of an execution, and an event that only former versions can tell.
	w.exec("UPDATE request SET run_began_at = '2026-12-24T10:01:00Z', run_ended_at = '2026-12-24T10:01:30Z' WHERE run_id = $1", jsonText(former[0].(map[string]any)["pipeline"]))
	count := func(version string) int {
		return len(read(version, teamA+"/history").body["history"].(map[string]any)["events"].([]any))
	}
	before, beforeLater := count(ucp.Version20261225), count(ucp.Version20270101)
	w.exec(`INSERT INTO event (actor_type, actor_id, recorded_by, agent_id, capacity_uid, type, category, source, data)
		SELECT 'system', 'a2p', 'a2p', agent_id, uid, 'capacity.observed', 'provider_observation', 'kubernetes', '{"resources":[{"kind":"Namespace","name":"x","state":"absent"}]}' FROM capacity WHERE name = 'team-a' AND agent_id = $1`, w.id("alice"))
	if after, afterLater := count(ucp.Version20261225), count(ucp.Version20270101); after != before+1 || afterLater != beforeLater {
		t.Errorf("with an event of resources alone, the history has %d events, before %d, and %d in 2027-01-01, before %d", after, before, afterLater, beforeLater)
	}
	_, later = compared(teamA+"/history", "execution", "events")
	said(later[len(later)-1], `{"began_at":"2026-12-24T10:01:00Z","ended_at":"2026-12-24T10:01:30Z","id":`+jsonText(jsonText(former[0].(map[string]any)["pipeline"]))+`}`)

	// Nobody has looked for long: a former reason in a message is of the version too.
	w.exec("UPDATE capacity SET observed_at = now() - interval '190 seconds'")
	for version, reason := range map[string]string{ucp.Version20261225: "kubernetes_unavailable", ucp.Version20270101: "provider_unavailable"} {
		if a := read(version, teamA); a.phase() != "unknown observation_stale" || !strings.Contains(a.raw, "with the reason "+reason) {
			t.Errorf("%s says of an old observation: %s", version, a.raw)
		}
	}
}

// GitLab refuses a request for good: each version has its own word for it, in the request and in its event.
func TestRefusedInEachVersion(t *testing.T) {
	w := newWorld(t)
	w.gitlab.set(on(http.MethodPost, mergeRequestCall, 400), nil)
	w.server.requestLimit = 450 * time.Millisecond
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.exec("UPDATE request SET refused_since = now() - interval '5 minutes', refusals = 5")
	w.server.requestLimit = 45 * time.Second
	w.deliver(1)
	w.wantRequest("not_submitted gitlab_refused merge_request_refused")
	for version, reason := range map[string]string{ucp.Version20261224: "gitlab_refused", ucp.Version20261225: "gitlab_refused", ucp.Version20270101: "change_refused"} {
		declare(t, version)
		w.server = w.start()
		requests, events := w.past("alice", "")
		if said := fmt.Sprint(events); requests[0]["reason"] != reason || !strings.Contains(said, "reason:"+reason) {
			t.Errorf("%s has the request %v and the events %s", version, requests[0], said)
		}
	}
}

func jsonText(v any) string {
	text, _ := json.Marshal(v)
	return string(text)
}

// A kind that is added later belongs to 2027-01-01, with a connection that no former version can say, and does
// not exist in them.
func TestKindAfterTheNeutralVersion(t *testing.T) {
	addLater(t, ucp.Version20270101)
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", `{"kinds":{"later":{},"namespace":{},"attachment":{}}}`)
	token := w.reader("backstage")
	accepted := w.send("alice", http.MethodPost, capacities, createLater, 1)
	w.want(accepted, 202, "")
	w.want(w.create("alice", 2), 202, "")
	if k := kindOf(w.get("alice", "/v1/kinds"), "later"); k["connects_by"] != "attachment" ||
		!strings.HasSuffix(k["description"].(string), " Its connection has the interface s3 and the attributes bucket, region and parts.") {
		t.Errorf("the kind says %v", k)
	}
	if got := jsonText(w.get("alice", laterX).capacity()["connection"]); got != `{"attributes":{"bucket":"a2p-later-x","parts":3,"region":"eu-west-1"},"interface":"s3"}` {
		t.Errorf("its connection is %s", got)
	}
	// The catalog has the forms of the former versions: it says nothing that its schema refuses.
	if e := w.entry(token, "later.x"); e == nil || e["connection"] != nil {
		t.Errorf("the catalog says %v", e)
	}

	// Both are merged, and the later one is attached: only who sees the kind can name it.
	w.gitlab.merge(1)
	w.gitlab.merge(2)
	w.follow()
	attachment := func(service string) string { return attach("y", service, "team-a", "cache") }
	w.want(w.send("alice", http.MethodPost, capacities, attachment("later.x"), 10), 202, "")
	w.gitlab.merge(3)
	w.follow()
	declare(t, former...)
	w.server = w.start()
	hidden := w.send("alice", http.MethodPost, capacities, strings.Replace(attachment("later.x"), `"y"`, `"z"`, 1), 11)
	unknown := w.send("alice", http.MethodPost, capacities, strings.Replace(attachment("nosuchkind.x"), `"y"`, `"z"`, 1), 12)
	w.want(hidden, 200, "invalid_parameters")
	if hidden.raw != unknown.raw || hidden.message()["path"] != "$.parameters.service" {
		t.Errorf("a service of a later kind is answered\n%s\nand one of no kind\n%s", hidden.raw, unknown.raw)
	}
	other := func(service string) reply {
		return w.send("alice", http.MethodPut, capacities+"/attachment.y", strings.Replace(rotation(2), "redis.orders", service, 1), 14)
	}
	if hidden, unknown := other("later.z"), other("nosuchkind.z"); hidden.code() != "invalid_parameters" || hidden.raw != unknown.raw {
		t.Errorf("a change to a service of a later kind is answered\n%s\nand one to one of no kind\n%s", hidden.raw, unknown.raw)
	}
	// Its credential can still be replaced.
	w.want(w.send("alice", http.MethodPut, capacities+"/attachment.y", strings.Replace(rotation(2), "redis.orders", "later.x", 1), 13), 202, "")
}
