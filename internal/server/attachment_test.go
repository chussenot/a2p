package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
)

const (
	attachmentsApplication = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-attachments"
	attachmentPath         = "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/a2p-att-x"
	attachmentSecret       = "/api/v1/namespaces/a2p-ns-team-a/secrets/a2p-att-cache"
	attachmentFile         = "platform/a2p-attachments/x.json"
	attachmentX            = "/v1/capacities/attachment.x"
	createAttachment       = `{"kind":"attachment","name":"x","parameters":{"service":"redis.orders","namespace":"team-a","alias":"cache","rotation":1}}`
	mayAttach              = `{"kinds":{"attachment":{},"redis":{},"namespace":{}}}`
	// attachment.x as bob asks for it, who has redis.stock and team-b.
	bobsAttachment = `{"kind":"attachment","name":"x","parameters":{"service":"redis.stock","namespace":"team-b","alias":"cache","rotation":1}}`
	// What an attachment says after a repair: the text of the design.
	repaired = "Argo CD repaired this attachment without delivering its credential: request another rotation"
	// What Argo CD 3.6.7 said of the operations of an attachment on the cluster of this
	// repository, where the Application was Synced and Healthy in all of them: while the job
	// runs, once it delivered, while a failed one is retried, once Argo CD gave up, and after
	// a repair, which runs no job.
	jobName   = "a2p-att-x-0000000-postsync-1798243200"
	jobRuns   = "waiting for completion of hook batch/Job/" + jobName
	wholeSync = "successfully synced (no more tasks)"
	retrying  = "one or more synchronization tasks completed unsuccessfully. Retrying attempt #2 at 10:01AM."
	gaveUp    = "one or more synchronization tasks completed unsuccessfully (retried 5 times)."
	healed    = "successfully synced (all tasks run)"
	// What the admission policy of platform/a2p/ answers, as Argo CD reports it of one object,
	// and of an operation: it begins with a fault of its own when a RoleBinding was refused.
	notTheOwners = `secrets "a2p-att-cache" is forbidden: ValidatingAdmissionPolicy 'a2p-attachment-owner' denied request: this namespace does not belong to the owner of the attachment`
	wrapped      = "one or more objects failed to apply, reason: error running kubectl auth reconcile: runtime error: invalid memory address or nil pointer dereference," + notTheOwners
)

// rotation is the body of a change of attachment.x to this rotation.
func rotation(n int) string {
	return fmt.Sprintf(`{"parameters":{"service":"redis.orders","namespace":"team-a","alias":"cache","rotation":%d}}`, n)
}

// newAttachmentWorld is a world whose agents declare every version of the capability and may
// request an attachment, and where alice has what attachment.x names, redis.orders and team-a,
// and bob has redis.stock and team-b.
func newAttachmentWorld(t *testing.T) *world {
	t.Helper()
	declare(t, former...)
	w := newWorld(t)
	w.policy("alice", mayAttach)
	w.policy("bob", mayAttach)
	w.owns("alice", "redis", "orders", capacity.Parameters{"plan": "small"})
	w.owns("alice", "namespace", "team-a", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	w.owns("bob", "redis", "stock", capacity.Parameters{"plan": "small"})
	w.owns("bob", "namespace", "team-b", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	return w
}

// owns gives an agent a Capacity that was merged before the test began: its file on main and
// its creation in the registry, without a merge request, so that those of the test keep their
// numbers. No observation is due for it.
func (w *world) owns(agent, kind, name string, p capacity.Parameters) {
	w.t.Helper()
	k, owner := withModule(kind), w.id(agent)
	content, err := k.Render(name, owner, p)
	if err != nil {
		w.t.Fatal(err)
	}
	w.gitlab.edit(func() { w.gitlab.files[k.Path(name)] = string(content) })
	uid, request := "cap-"+digestOf(kind + "." + name)[:32], "req-"+digestOf(kind + "." + name)[:32]
	w.exec("INSERT INTO capacity (uid, kind, name, agent_id, next_observation_at) VALUES ($1, $2, $3, $4, NULL)", uid, kind, name, owner)
	w.exec(`INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, parameters, status, branch, decided_at)
		VALUES ($1, $2, $3, $3, 'create', $4, 'merged', $5, '2026-12-24T09:00:00Z')`, request, uid, owner, p, "a2p/"+kind+"/"+name+"/"+request)
}

// attached is what Argo CD reports of the Application of attachment.x. The zero value is an
// Application that is as the file of main, synchronised and healthy, without an operation.
type attached struct {
	name     string // of the attachment, when it is not x
	file     string // the file it was made from, when main has none or another
	compared int    // the rotation of the source Argo CD compared, when it is not the file's
	deleting bool

	sync, health string // Synced and Healthy, unless set
	condition    string // "type: message"

	phase, message string // of the last operation: none without a phase, and what Argo CD says of such a one without a message
	synced         int    // the rotation of the source it synchronized, when it is not the file's
	former         bool   // it synchronized the chart of another commit
	some           string // the kind of the one resource it synchronized, as a repair does: all without
	asked          string // more of the operation, as `"dryRun":true`
	refused        string // what Kubernetes answered about an object
}

func (w *world) attached(a attached) {
	w.t.Helper()
	if a.name == "" {
		a.name = "x"
	}
	if a.file == "" {
		a.file = w.gitlab.files[strings.Replace(attachmentFile, "x.json", a.name+".json", 1)]
	}
	var app struct {
		Spec struct {
			Source struct {
				Helm struct {
					ValuesObject struct {
						Rotation int `json:"rotation"`
					} `json:"valuesObject"`
				} `json:"helm"`
			} `json:"source"`
		} `json:"spec"`
	}
	var object map[string]any
	if json.Unmarshal([]byte(a.file), &app) != nil || json.Unmarshal([]byte(a.file), &object) != nil {
		w.t.Fatalf("no file of an attachment: %q", a.file)
	}
	desired, _ := json.Marshal(object["spec"].(map[string]any)["source"])
	source := func(rotation int) string {
		if rotation == 0 {
			return string(desired)
		}
		was := fmt.Sprintf(`"rotation":%d`, app.Spec.Source.Helm.ValuesObject.Rotation)
		if !strings.Contains(string(desired), was) {
			w.t.Fatalf("the source has no %s: %s", was, desired)
		}
		return strings.Replace(string(desired), was, fmt.Sprintf(`"rotation":%d`, rotation), 1)
	}
	synced := source(a.synced)
	if a.former {
		synced = strings.Replace(synced, `"targetRevision":"main"`, `"targetRevision":"`+sha(1)+`"`, 1)
	}
	if a.sync == "" {
		a.sync = "Synced"
	}
	if a.health == "" {
		a.health = "Healthy"
	}
	conditions := "null"
	if kind, message, ok := strings.Cut(a.condition, ": "); ok {
		conditions = fmt.Sprintf(`[{"type":%q,"message":%q}]`, kind, message)
	}
	// A whole operation names no resources, and has the job among its results; a repair names
	// those it synchronizes and runs no job.
	job := map[string]string{"Running": "Running", "Succeeded": "Succeeded", "Failed": "Failed", "Error": "Failed"}[a.phase]
	if strings.Contains(a.message, "Retrying") {
		job = "Failed"
	}
	if a.message == "" {
		a.message = map[string]string{"Running": jobRuns, "Succeeded": wholeSync, "Failed": gaveUp}[a.phase]
		if a.some != "" {
			a.message = healed
		}
	}
	resources := `[{"kind":"Secret","namespace":"a2p-ns-team-a","name":"a2p-att-cache","status":"Synced"}]`
	operation := ""
	if a.phase != "" {
		some := ""
		if a.some != "" {
			some = fmt.Sprintf(`,"autoHealAttemptsCount":1,"resources":[{"kind":%q,"namespace":"a2p-ns-team-a","name":"a2p-att-cache"}]`, a.some)
		}
		if a.asked != "" {
			some += "," + a.asked
		}
		results := `{"kind":"Secret","namespace":"a2p-ns-team-a","name":"a2p-att-cache","status":"Synced","message":"secret/a2p-att-cache configured","syncPhase":"Sync"}`
		switch {
		case a.refused != "":
			results = fmt.Sprintf(`{"kind":"Secret","namespace":"a2p-ns-team-a","name":"a2p-att-cache","status":"SyncFailed","message":%q,"syncPhase":"Sync"}`, a.refused)
		case a.some == "" && job != "":
			results += fmt.Sprintf(`,{"group":"batch","kind":"Job","namespace":"a2p-redis-orders","name":%q,"hookType":"PostSync","hookPhase":%q,"syncPhase":"PostSync"}`, jobName, job)
			if job == "Failed" { // a failed job stays, and is listed as a hook: it is no resource of the attachment
				resources = strings.TrimSuffix(resources, "]") + fmt.Sprintf(`,{"group":"batch","kind":"Job","namespace":"a2p-redis-orders","name":%q,"hook":true,"health":{"status":"Degraded"}}]`, jobName)
			}
		}
		operation = fmt.Sprintf(`,"operationState":{"phase":%q,"message":%q,"operation":{"sync":{"prune":true,"revision":%q,"source":%s%s}},"syncResult":{"revision":%q,"source":%s,"resources":[%s]}}`,
			a.phase, a.message, sha(2), synced, some, sha(2), synced, results)
	}
	content, _ := json.Marshal(object) // the keys in their order: spec is the last
	live := fmt.Sprintf(`%s,"status":{"sync":{"status":%q,"comparedTo":{"source":%s}},"health":{"status":%q},"resources":%s,"conditions":%s%s}}`,
		strings.TrimSuffix(string(content), "}"), a.sync, source(a.compared), a.health, resources, conditions, operation)
	if a.deleting {
		live = strings.Replace(live, `"metadata":{`, `"metadata":{"deletionTimestamp":"2026-12-25T00:00:00Z",`, 1)
	}
	w.kube.edit(func() { w.kube.objects[strings.TrimSuffix(attachmentPath, "x")+a.name] = live })
}

// attachmentsDelivered makes a2p-attachments report the revision it compared and, unless
// status is empty, the Application of attachment.x.
func (w *world) attachmentsDelivered(compared int, status string) {
	w.delivers(attachmentsApplication, "a2p-att-x", compared, status)
}

// attachment is what alice reads of attachment.x after an observation, which must give this phase.
func (w *world) attachment(phase string) reply {
	w.t.Helper()
	w.observe()
	a := w.get("alice", attachmentX)
	if a.phase() != phase {
		w.t.Fatalf("phase %q, want %q: %s", a.phase(), phase, a.raw)
	}
	return a
}

// says fails unless the answer has this text.
func (w *world) says(a reply, text string) {
	w.t.Helper()
	if !strings.Contains(a.raw, text) {
		w.t.Errorf("%q is not in %s", text, a.raw)
	}
}

// mergedAttachment makes attachment.x of alice, by merge request 1, which is merged as commit
// 2 and executed. Its Application is not there yet.
func (w *world) mergedAttachment() reply {
	w.t.Helper()
	accepted := w.send("alice", http.MethodPost, capacities, createAttachment, 1)
	w.want(accepted, 202, "")
	w.gitlab.merge(1) // commit 2
	w.attachmentsDelivered(2, "Synced")
	return accepted
}

// readyAttachment makes attachment.x a ready Capacity of alice, and returns its receipt.
func (w *world) readyAttachment() reply {
	w.t.Helper()
	accepted := w.mergedAttachment()
	w.attached(attached{phase: "Succeeded"})
	w.attachment("ready observed")
	return accepted
}

// rotated requests the rotation n of attachment.x, which must be accepted, and has it merged
// and executed. It returns the file of before.
func (w *world) rotated(n int) (former string) {
	w.t.Helper()
	former = w.gitlab.files[attachmentFile]
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(n), 100+n), 202, "")
	w.gitlab.merge(len(w.gitlab.requests))
	w.attachmentsDelivered(w.gitlab.head, "Synced")
	if now := w.gitlab.files[attachmentFile]; now == former || !strings.Contains(now, fmt.Sprintf(`"rotation": %d`, n)) {
		w.t.Fatalf("the file after the rotation %d: %s", n, now)
	}
	return former
}

// What an attachment says of itself to an agent that may request one: four required
// parameters, three of them immutable, and that it cannot be attached itself. Then what is
// refused of its parameters, and what a policy can limit.
func TestAttachmentKind(t *testing.T) {
	w := newAttachmentWorld(t)
	kinds := w.get("alice", "/v1/kinds")
	w.want(kinds, 200, "")
	kind := kindOf(kinds, "attachment")
	if kind == nil || kind["attachable"] != nil || kind["provisioner"] != "argocd" || !strings.Contains(kind["description"].(string), "a2p never reads it") {
		t.Fatalf("attachment for alice: %s", kinds.raw)
	}
	var names []string
	for _, p := range kind["parameters"].([]any) {
		p := p.(map[string]any)
		name := p["name"].(string)
		names = append(names, name)
		if _, immutable := p["immutable"]; p["required"] != true || p["values"] != nil || immutable != (name != "rotation") || immutable && p["immutable"] != true {
			t.Errorf("the parameter %s: %v", name, p)
		}
		want := map[string][3]any{"service": {"string", 3.0, 64.0}, "namespace": {"string", 1.0, 40.0}, "alias": {"string", 1.0, 20.0}, "rotation": {"integer", 1.0, 1000000.0}}[name]
		if p["type"] != want[0] || p["minimum"] != want[1] || p["maximum"] != want[2] {
			t.Errorf("the parameter %s: %v", name, p)
		}
	}
	if !reflect.DeepEqual(names, []string{"service", "namespace", "alias", "rotation"}) {
		t.Errorf("the parameters: %v", names)
	}
	if redis := kindOf(kinds, "redis"); redis == nil || redis["attachable"] != true {
		t.Errorf("redis beside it: %v", redis)
	}
	// platform/apps/a2p-attachments.yaml applies its directory, as the execution expects.
	t.Run("parent", TestParentApplications)

	for parameter, values := range map[string][]string{
		"service":   {`"cache.orders"`, `"namespace.team-a"`, `"attachment.y"`, `"orders"`, `5`},
		"namespace": {`"Team A"`, `""`},
		"alias":     {`"Cache"`, `""`, `"a23456789012345678901"`},
		"rotation":  {`0`, `1000001`, `"1"`},
	} {
		for _, value := range values {
			var p map[string]json.RawMessage
			_ = json.Unmarshal([]byte(rotation(1)), &p)
			var parameters map[string]json.RawMessage
			_ = json.Unmarshal(p["parameters"], &parameters)
			parameters[parameter] = json.RawMessage(value)
			body, _ := json.Marshal(map[string]any{"kind": "attachment", "name": "x", "parameters": parameters})
			a := w.send("alice", http.MethodPost, capacities, string(body), 1)
			w.want(a, 200, "invalid_parameters")
			if m := a.message(); len(a.body["messages"].([]any)) != 1 || m["path"] != "$.parameters."+parameter {
				t.Errorf("%s %s: %s", parameter, value, a.raw)
			}
		}
	}
	w.wantWrites(0)

	// A policy can limit the rotation, as any number; it cannot list values for it.
	w.policy("alice", `{"kinds":{"attachment":{"max":{"rotation":3}},"namespace":{}}}`)
	limited := kindOf(w.get("alice", "/v1/kinds"), "attachment")["parameters"].([]any)[3].(map[string]any)
	if limited["maximum"] != 3.0 {
		t.Errorf("the rotation of an agent whose policy limits it: %v", limited)
	}
	over := w.send("alice", http.MethodPost, capacities, strings.Replace(createAttachment, `"rotation":1`, `"rotation":4`, 1), 1)
	w.want(over, 200, "limit_exceeded")
	if over.message()["path"] != "$.parameters.rotation" {
		t.Errorf("a rotation above the limit: %s", over.raw)
	}
	if _, err := capacity.ParsePolicy([]byte(`{"kinds":{"attachment":{"values":{"rotation":["1"]}}}}`)); err == nil || !strings.Contains(err.Error(), `no listed values for "rotation"`) {
		t.Errorf("a policy with values for rotation: %v", err)
	}
	w.wantWrites(0)
}

// The life of an attachment: one file in a2p-attachments, a connection that names the Secret
// from the first inspection on, the execution of a cache with a2p-attachments as the parent
// that delivers, one resource, a rotation that only goes up, and a release that says what
// ends, and is over when the Application is gone.
func TestAttachmentLifecycle(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.get("alice", attachmentX), 200, "not_found")
	accepted := w.send("alice", http.MethodPost, capacities, createAttachment, 1)
	w.want(accepted, 202, "")
	asked := map[string]any{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1.0}
	if receipt := accepted.body["receipt"].(map[string]any); receipt["id"] != "attachment.x" || !reflect.DeepEqual(receipt["parameters"], asked) {
		t.Errorf("the receipt: %s", accepted.raw)
	}
	requested := w.gitlab.branches[w.gitlab.made[0]]
	if requested.action != "create" || requested.path != attachmentFile {
		t.Errorf("the merge request writes %s %s: %s", requested.action, requested.path, requested.content)
	}
	for _, written := range []string{
		`"name": "a2p-att-x"`, `"path": "platform/attachment"`, `"serviceKind": "redis"`, `"service": "orders"`, `"serviceNamespace": "a2p-redis-orders"`,
		`"namespace": "team-a"`, `"alias": "cache"`, `"rotation": 1`, `"owner": "` + w.id("alice") + `"`, `"limit": 5`,
		`"resources-finalizer.argocd.argoproj.io"`, `"post-delete-finalizer.argocd.argoproj.io"`, `"post-delete-finalizer.argocd.argoproj.io/cleanup"`,
	} {
		if !strings.Contains(requested.content, written) {
			t.Errorf("the file has no %s: %s", written, requested.content)
		}
	}
	connection := map[string]any{"secret": map[string]any{
		"namespace": "a2p-ns-team-a", "name": "a2p-att-cache", "keys": []any{"host", "port", "username", "password", "url", "rotation"},
	}}
	connected := func(a reply) {
		t.Helper()
		if !reflect.DeepEqual(a.capacity()["connection"], connection) {
			t.Errorf("the connection of attachment.x, %s: %s", a.capacity()["phase"], a.raw)
		}
	}
	connected(w.attachment("requested awaiting_merge"))
	if list := w.get("alice", capacities); !strings.Contains(list.raw, `"id":"attachment.x"`) || strings.Contains(list.raw+accepted.raw, "connection") {
		t.Errorf("the list or the receipt has a connection, or the list no attachment: %s\n%s", list.raw, accepted.raw)
	}

	w.gitlab.merge(1) // commit 2
	first := w.gitlab.files[attachmentFile]
	if owner, p, err := withModule("attachment").Parse("x", []byte(first)); err != nil || owner != w.id("alice") || p["rotation"] != 1 || p["service"] != "redis.orders" {
		t.Errorf("%v: %s", err, first)
	}
	// What a2p-caches says of an Application of that name is nothing to an attachment.
	w.delivers(cachesApplication, "a2p-att-x", 2, "Synced")
	if status, message := applied(w.attachment("unknown execution_unknown")); status != "Unknown" || !strings.Contains(message, "no Application a2p-attachments.") {
		t.Errorf("without a2p-attachments: %s, %s", status, message)
	}
	w.attachmentsDelivered(1, "")
	w.attachment("provisioning awaiting_execution")
	w.attachmentsDelivered(2, "Synced")
	w.kube.edit(func() { w.kube.objects[attachmentPath] = first })
	w.attachment("reconciling awaiting_provider")
	w.attached(attached{sync: "OutOfSync", health: "Missing"})
	w.says(w.attachment("reconciling awaiting_provider"), "Argo CD is installing the attachment: OutOfSync, Missing.")
	w.attached(attached{phase: "Running", message: jobRuns})
	w.says(w.attachment("reconciling awaiting_provider"), "Argo CD: "+jobRuns)
	w.attached(attached{phase: "Succeeded"})
	ready := w.attachment("ready observed")
	connected(ready)
	if !reflect.DeepEqual(ready.capacity()["resources"], []any{map[string]any{"kind": "Application", "name": "a2p-att-x", "state": "matching"}}) {
		t.Errorf("the resources of an attachment are not its Application alone: %s", ready.raw)
	}

	// A rotation only goes up, and the three other parameters cannot be changed.
	writes := w.writes()
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(1), 2), 200, "no_change")
	w.wantWrites(writes)
	w.rotated(2) // merge request 2, commit 3
	writes = w.writes()
	paths := func(a reply) (paths []string) {
		for _, m := range a.body["messages"].([]any) {
			paths = append(paths, m.(map[string]any)["path"].(string))
		}
		return paths
	}
	for body, want := range map[string][]string{
		rotation(1): {"$.parameters.rotation"},
		strings.Replace(rotation(1), "cache", "other", 1):                                                             {"$.parameters.alias", "$.parameters.rotation"},
		strings.Replace(rotation(2), "cache", "other", 1):                                                             {"$.parameters.alias"},
		strings.Replace(rotation(3), "cache", "other", 1):                                                             {"$.parameters.alias"},
		strings.Replace(rotation(3), "team-a", "team-b", 1):                                                           {"$.parameters.namespace"},
		strings.Replace(rotation(3), "redis.orders", "redis.other", 1):                                                {"$.parameters.service"},
		strings.NewReplacer("redis.orders", "redis.other", "team-a", "team-b", "cache", "other").Replace(rotation(1)): {"$.parameters.service", "$.parameters.namespace", "$.parameters.alias", "$.parameters.rotation"},
	} {
		a := w.send("alice", http.MethodPut, attachmentX, body, 3)
		w.want(a, 200, "invalid_parameters")
		if got := paths(a); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: refused at %v, want %v: %s", body, got, want, a.raw)
		}
	}
	lower := w.send("alice", http.MethodPut, attachmentX, rotation(1), 3)
	if content := lower.message()["content"].(string); !strings.Contains(content, "only goes up") || lower.message()["severity"] != "recoverable" {
		t.Errorf("a rotation that goes down: %s", lower.raw)
	}
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(2), 3), 200, "no_change")
	w.wantWrites(writes)

	// The rotation 2 was merged: the credential of the first one is no evidence for it.
	w.attachmentsDelivered(2, "Synced")
	w.attached(attached{file: first, phase: "Succeeded"})
	w.attachment("provisioning awaiting_execution")
	w.attachmentsDelivered(3, "Synced")
	w.attached(attached{compared: 1, phase: "Succeeded", synced: 1})
	w.says(w.attachment("reconciling awaiting_provider"), "Argo CD has not looked at the attachment since its last change.")
	w.attached(attached{sync: "OutOfSync", phase: "Succeeded", synced: 1})
	w.says(w.attachment("reconciling awaiting_provider"), "OutOfSync, Healthy")
	w.attached(attached{phase: "Succeeded", synced: 1})
	w.says(w.attachment("reconciling awaiting_provider"), "Argo CD has not delivered the credential of this rotation yet.")
	w.attached(attached{phase: "Succeeded"})
	connected(w.attachment("ready observed"))

	second := w.gitlab.files[attachmentFile]
	w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 4), 202, "")
	release := w.gitlab.requests[2]
	if removed := w.gitlab.branches[release.branch]; removed.action != "delete" || removed.path != attachmentFile {
		t.Errorf("the release writes %s %s", removed.action, removed.path)
	}
	for _, told := range []string{"Merging destroys the user and the password of the attachment", "the credential stops working", "the pods that use it will fail"} {
		if !strings.Contains(release.description, told) {
			t.Errorf("the owner is not told that %s: %s", told, release.description)
		}
	}
	w.gitlab.merge(3) // commit 4
	connected(w.attachment("releasing awaiting_execution"))
	w.attachmentsDelivered(4, "")
	// Argo CD reports such an error during a release that ends well: it is not read.
	w.attached(attached{file: second, deleting: true, phase: "Succeeded", condition: `DeletionError: roles.rbac.authorization.k8s.io "a2p-att-0end-x" not found`})
	releasing := w.attachment("releasing awaiting_provider")
	w.says(releasing, "Resources are being removed.")
	if strings.Contains(releasing.raw, "DeletionError") || strings.Contains(releasing.raw, "a2p-att-0end-x") {
		t.Errorf("Argo CD's own message of a deletion is in the answer: %s", releasing.raw)
	}
	w.want(w.send("bob", http.MethodPost, capacities, bobsAttachment, 5), 200, "name_unavailable")
	w.kube.edit(func() { delete(w.kube.objects, attachmentPath) })
	w.says(w.attachment("released resources_gone"), "No resource is left.")
	w.want(w.send("bob", http.MethodPost, capacities, bobsAttachment, 5), 202, "")
	for _, a := range []reply{accepted, ready, lower} {
		if strings.Contains(a.raw, "redis://") {
			t.Errorf("an answer has an address with a credential: %s", a.raw)
		}
	}
}

// The six rules of the design, in their order: the phase of an attachment that is on main and
// executed is the first that applies.
func TestAttachmentEvidence(t *testing.T) {
	for _, tt := range []struct {
		name  string
		app   *attached // nil: Argo CD has no such Application
		phase string
		says  string
	}{
		// 1. What the rules of a cache give, unless that is ready.
		{"rule 1: no Application", nil, "drifted differs_from_main", ""},
		{"rule 1: being deleted", &attached{deleting: true, phase: "Succeeded"}, "drifted differs_from_main", ""},
		{"rule 1: not compared since its last change, though an operation succeeded", &attached{compared: 9, phase: "Succeeded"}, "reconciling awaiting_provider", "has not looked at the attachment"},
		{"rule 1: nothing installed yet", &attached{sync: "OutOfSync", health: "Missing"}, "reconciling awaiting_provider", "Argo CD is installing the attachment: OutOfSync, Missing."},
		{"rule 1: an error of Argo CD", &attached{sync: "Unknown", condition: "ComparisonError: cannot render", phase: "Succeeded"}, "degraded provider_error", "Argo CD: cannot render"},
		{"rule 1: an object that Kubernetes refuses, while Argo CD retries", &attached{sync: "OutOfSync", health: "Missing", phase: "Running", message: wrapped + ". Retrying attempt #1 at 10:00AM.", refused: notTheOwners}, "degraded provider_error", "Argo CD: secrets \\\"a2p-att-cache\\\" is forbidden: ValidatingAdmissionPolicy 'a2p-attachment-owner' denied request: this namespace does not belong to the owner of the attachment"},
		{"rule 1: an object that Kubernetes refused, once Argo CD gave up", &attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: wrapped + " (retried 5 times).", refused: notTheOwners}, "degraded provider_error", "this namespace does not belong to the owner of the attachment"},
		{"rule 1: changed by hand since an operation that succeeded", &attached{sync: "OutOfSync", phase: "Succeeded"}, "reconciling awaiting_provider", "OutOfSync, Healthy"},
		// 2. Reconciling while an operation runs, its retries included, with Argo CD's message.
		{"rule 2: the job has not ended", &attached{phase: "Running", message: jobRuns}, "reconciling awaiting_provider", "Argo CD: " + jobRuns},
		{"rule 2: a retry after the job failed", &attached{phase: "Running", message: retrying}, "reconciling awaiting_provider", "Argo CD: " + retrying},
		{"rule 2: a repair that runs", &attached{phase: "Running", message: "syncing", some: "Secret"}, "reconciling awaiting_provider", "Argo CD: syncing"},
		{"rule 2: an operation that is being stopped", &attached{phase: "Terminating", message: "operation is terminating"}, "reconciling awaiting_provider", "Argo CD: operation is terminating"},
		// 3. Degraded with the fixed message after an operation of some resources only.
		{"rule 3: a repair that succeeded", &attached{phase: "Succeeded", message: healed, some: "Secret"}, "degraded provider_error", repaired},
		{"rule 3: a repair that failed", &attached{phase: "Failed", message: gaveUp, some: "Role"}, "degraded provider_error", repaired},
		{"rule 3: a dry run", &attached{phase: "Succeeded", asked: `"dryRun":true`}, "degraded provider_error", repaired},
		{"rule 3: a synchronization that runs no hook", &attached{phase: "Succeeded", asked: `"syncStrategy":{"apply":{"force":true}}`}, "degraded provider_error", repaired},
		// 4. Degraded with Argo CD's message after an operation that failed.
		{"rule 4: the job failed", &attached{phase: "Failed", message: gaveUp}, "degraded provider_error", "Argo CD: " + gaveUp},
		{"rule 4: an operation in error", &attached{phase: "Error", message: "application controller could not run the hook"}, "degraded provider_error", "Argo CD: application controller could not run the hook"},
		{"rule 4: an operation that failed with the refusal of the owners' policy", &attached{phase: "Failed", message: wrapped + " (retried 5 times)."}, "degraded provider_error", "Argo CD: one or more objects failed to apply, reason: error running kubectl auth reconcile: runtime error: invalid memory address or nil pointer dereference,secrets"},
		{"rule 4: the job of the former rotation failed", &attached{phase: "Failed", message: gaveUp, synced: 9}, "degraded provider_error", "Argo CD: " + gaveUp},
		// 5. Ready when the last operation was for the desired source.
		{"rule 5: a whole operation that succeeded for this rotation", &attached{phase: "Succeeded", message: wholeSync}, "ready observed", ""},
		{"rule 5: the same, asked for in Argo CD", &attached{phase: "Succeeded", asked: `"syncStrategy":{"hook":{}}`}, "ready observed", ""},
		{"rule 5: a new commit of the chart that changes nothing", &attached{phase: "Succeeded", former: true}, "ready observed", ""},
		// 6. Reconciling.
		{"rule 6: no operation yet", &attached{}, "reconciling awaiting_provider", "Argo CD has not delivered the credential of this rotation yet."},
		{"rule 6: a new commit of the chart and another rotation", &attached{phase: "Succeeded", former: true, synced: 9}, "reconciling awaiting_provider", "Argo CD has not delivered the credential of this rotation yet."},
		{"rule 1: a new commit of the chart that Argo CD has yet to apply", &attached{sync: "OutOfSync", phase: "Succeeded", former: true}, "reconciling awaiting_provider", "OutOfSync, Healthy"},
		{"rule 6: the operation of the former rotation", &attached{phase: "Succeeded", synced: 9}, "reconciling awaiting_provider", "Argo CD has not delivered the credential of this rotation yet."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newAttachmentWorld(t)
			w.mergedAttachment()
			if tt.app != nil {
				w.attached(*tt.app)
			}
			a := w.attachment(tt.phase)
			w.observed(t, a)
			w.says(a, tt.says)
			if tt.says != repaired && strings.Contains(a.raw, repaired) {
				t.Errorf("the message of a repair, without one: %s", a.raw)
			}
		})
	}
}

// The table of failures of the design, one case per row: what the agent sees of each, and
// what ends it, as far as the server is concerned. What the jobs do is the chart's.
func TestAttachmentFailures(t *testing.T) {
	missing := `namespaces "a2p-ns-team-a" not found`
	rows := []struct {
		name string
		test func(w *world)
	}{
		{"the namespace or the service is not there yet", func(w *world) {
			w.mergedAttachment()
			w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Running", message: "one or more objects failed to apply, reason: " + missing + ". Retrying attempt #1 at 10:00AM.", refused: missing})
			w.says(w.attachment("degraded provider_error"), `Argo CD: namespaces \"a2p-ns-team-a\" not found`)
			// It exists before the retries end.
			w.attached(attached{phase: "Running", message: jobRuns})
			w.attachment("reconciling awaiting_provider")
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
			// Or it does not: after the last retry, the remedy is a new rotation.
			w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: "one or more objects failed to apply, reason: " + missing + " (retried 5 times).", refused: missing})
			w.says(w.attachment("degraded provider_error"), `not found`)
			w.rotated(2)
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"the job fails, the service being down", func(w *world) {
			w.readyAttachment()
			w.rotated(2)
			w.attached(attached{phase: "Running", message: retrying})
			w.says(w.attachment("reconciling awaiting_provider"), "Argo CD: "+retrying)
			w.attached(attached{phase: "Failed", message: gaveUp})
			w.says(w.attachment("degraded provider_error"), "Argo CD: "+gaveUp)
			// A new rotation.
			w.rotated(3)
			w.attached(attached{phase: "Failed", message: gaveUp, synced: 2})
			w.attachment("degraded provider_error")
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"the job stops after it altered the user", func(w *world) {
			w.readyAttachment()
			w.rotated(2)
			w.attached(attached{phase: "Running", message: retrying})
			w.attachment("reconciling awaiting_provider")
			// Argo CD's next attempt runs the job again, which makes another password.
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
			// Or every attempt stops: degraded after the last one, until a new rotation.
			w.attached(attached{phase: "Failed", message: gaveUp})
			w.attachment("degraded provider_error")
			w.want(w.send("alice", http.MethodPut, attachmentX, rotation(2), 9), 200, "no_change")
			w.want(w.send("alice", http.MethodPut, attachmentX, rotation(1), 9), 200, "invalid_parameters")
			w.rotated(3)
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"the users of the service were lost, its namespace intact", func(w *world) {
			w.readyAttachment()
			// Nothing of the Application changes: ready, until the next whole synchronization.
			w.attachment("ready observed")
			w.attached(attached{phase: "Running", message: jobRuns})
			w.attachment("reconciling awaiting_provider")
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
			w.rotated(2) // at any time
		}},
		{"the namespace of the service was deleted by hand and made again", func(w *world) {
			w.readyAttachment()
			// Argo CD repairs the Role and the ServiceAccount of the job, which went with it.
			w.attached(attached{phase: "Succeeded", message: healed, some: "ServiceAccount"})
			w.says(w.attachment("degraded provider_error"), repaired)
			w.rotated(2)
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"a whole synchronization at an unchanged rotation while the service does not answer", func(w *world) {
			w.readyAttachment()
			w.attached(attached{phase: "Running", message: retrying})
			w.says(w.attachment("reconciling awaiting_provider"), "Argo CD: "+retrying)
			w.attached(attached{phase: "Failed", message: gaveUp})
			w.says(w.attachment("degraded provider_error"), "Argo CD: "+gaveUp)
			// The service answers: the next synchronization finds the delivered password.
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"the Secret is deleted by hand", func(w *world) {
			w.readyAttachment()
			// Where Argo CD made an empty one by a repair.
			w.attached(attached{phase: "Succeeded", message: healed, some: "Secret"})
			w.says(w.attachment("degraded provider_error"), repaired)
			// Where it synchronized everything: the job delivered a new password.
			w.attached(attached{phase: "Succeeded", message: wholeSync})
			w.attachment("ready observed")
			// A repair after the job failed for this source is no delivery either.
			w.attached(attached{phase: "Failed", message: gaveUp})
			w.attachment("degraded provider_error")
			w.attached(attached{phase: "Succeeded", some: "Secret"})
			w.says(w.attachment("degraded provider_error"), repaired)
			w.rotated(2)
			w.attached(attached{phase: "Succeeded", synced: 1, some: "Secret"})
			w.says(w.attachment("degraded provider_error"), repaired)
			w.attached(attached{phase: "Succeeded"})
			w.attachment("ready observed")
		}},
		{"the data of the Secret is changed by hand", func(w *world) {
			w.readyAttachment()
			w.kube.edit(func() {
				w.kube.objects[attachmentSecret] = `{"metadata":{"annotations":{"a2p.chussenot.github.io/rotation":"1"}},"data":{"password":"aHVudGVyMg=="}}`
				w.kube.seen = nil
			})
			ready := w.attachment("ready observed")
			w.kube.edit(func() {
				if !reflect.DeepEqual(w.kube.seen, []string{attachmentsApplication, attachmentPath}) {
					w.t.Errorf("an observation asks Kubernetes for %v", w.kube.seen)
				}
				w.kube.objects[attachmentSecret] = `{"data":{}}`
				w.kube.seen = nil
			})
			emptied := w.attachment("ready observed")
			w.kube.edit(func() {
				if len(w.kube.seen) != 2 {
					w.t.Errorf("an observation asks Kubernetes for %v", w.kube.seen)
				}
			})
			if strings.Contains(ready.raw+emptied.raw+w.logs.String(), "aHVudGVyMg") || strings.Contains(ready.raw+emptied.raw, "hunter2") {
				w.t.Errorf("the server read the Secret: %s", ready.raw)
			}
			w.rotated(2)
		}},
		{"the service or the namespace came to another agent, or the service is gone", func(w *world) {
			w.mergedAttachment()
			w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: wrapped + " (retried 5 times).", refused: notTheOwners})
			a := w.attachment("degraded provider_error")
			w.says(a, "this namespace does not belong to the owner of the attachment")
			if strings.Contains(a.raw, w.id("bob")) || strings.Contains(a.raw, "bob") {
				w.t.Errorf("the refusal names an agent: %s", a.raw)
			}
			// A rotation does not help.
			w.rotated(2)
			w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Running", message: wrapped + ". Retrying attempt #1 at 10:00AM.", refused: notTheOwners})
			w.says(w.attachment("degraded provider_error"), "this namespace does not belong to the owner of the attachment")
			// The service is gone: its namespace is.
			w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: "one or more objects failed to apply (retried 5 times).", refused: `namespaces "a2p-redis-orders" not found`})
			w.says(w.attachment("degraded provider_error"), `namespaces \"a2p-redis-orders\" not found`)
			// The release of the attachment ends it.
			w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 9), 202, "")
		}},
		{"the attachment is released while its synchronization fails, or before it was delivered", func(w *world) {
			w.mergedAttachment()
			w.attached(attached{phase: "Running", message: retrying})
			w.attachment("reconciling awaiting_provider")
			file := w.gitlab.files[attachmentFile]
			w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 9), 202, "")
			w.gitlab.merge(2) // commit 3
			w.attachmentsDelivered(3, "")
			// The deletion waits for the retries, then for the job that drops the user.
			w.attached(attached{file: file, deleting: true, phase: "Running", message: retrying})
			w.says(w.attachment("releasing awaiting_provider"), "Resources are being removed.")
			w.attached(attached{file: file, deleting: true, phase: "Failed", message: gaveUp})
			releasing := w.attachment("releasing awaiting_provider")
			if strings.Contains(releasing.raw, gaveUp) {
				w.t.Errorf("an attachment that is released says how its synchronization failed: %s", releasing.raw)
			}
			w.kube.edit(func() { delete(w.kube.objects, attachmentPath) })
			w.attachment("released resources_gone")
		}},
		{"the PostDelete job fails", func(w *world) {
			w.readyAttachment()
			file := w.gitlab.files[attachmentFile]
			w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 9), 202, "")
			w.gitlab.merge(2) // commit 3
			// The parent is not held up: its operation for that commit succeeded, while the child is still listed.
			w.kube.edit(func() {
				w.kube.objects[attachmentsApplication] = fmt.Sprintf(`{"status":{"sync":{"revision":%q},
					"resources":[{"kind":"Application","namespace":"argocd","name":"a2p-att-x","status":"OutOfSync"}],
					"operationState":{"phase":"Succeeded","operation":{"sync":{"revision":%q}},"syncResult":{"revision":%q,"resources":[]}}}}`, sha(3), sha(3), sha(3))
			})
			w.attached(attached{file: file, deleting: true, phase: "Succeeded", condition: "DeletionError: PostDelete hook(s) failed: job a2p-att-0end-x failed"})
			releasing := w.attachment("releasing awaiting_provider")
			w.says(releasing, "Resources are being removed.")
			if status, _ := applied(releasing); status != "True" || strings.Contains(releasing.raw, "PostDelete") || strings.Contains(releasing.raw, "DeletionError") {
				w.t.Errorf("the removal was executed, and Argo CD's own message stays in Argo CD: %s", releasing.raw)
			}
			// Argo CD makes the job again until it succeeds: it ends by itself.
			w.attachmentsDelivered(3, "")
			w.attachment("releasing awaiting_provider")
			w.kube.edit(func() { delete(w.kube.objects, attachmentPath) })
			w.attachment("released resources_gone")
		}},
		{"the job can never succeed", func(w *world) {
			w.readyAttachment()
			file := w.gitlab.files[attachmentFile]
			w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 9), 202, "")
			w.gitlab.merge(2) // commit 3
			w.attachmentsDelivered(3, "")
			w.attached(attached{file: file, deleting: true, phase: "Succeeded", condition: "DeletionError: PostDelete hook(s) failed: job a2p-att-0end-x failed"})
			for range 3 {
				w.attachment("releasing awaiting_provider")
			}
			// Its name is not free, and it does not delay another: y is requested, merged and delivered.
			w.want(w.send("bob", http.MethodPost, capacities, bobsAttachment, 5), 200, "name_unavailable")
			other := strings.NewReplacer(`"x"`, `"y"`, "cache", "other").Replace(createAttachment)
			w.want(w.send("alice", http.MethodPost, capacities, other, 6), 202, "")
			w.gitlab.merge(3) // commit 4
			w.delivers(attachmentsApplication, "a2p-att-y", 4, "Synced")
			w.attached(attached{name: "y", phase: "Succeeded"})
			w.observe()
			if a := w.get("alice", capacities+"/attachment.y"); a.phase() != "ready observed" {
				w.t.Errorf("another attachment, while one cannot end: %s", a.raw)
			}
			w.attachment("releasing awaiting_provider")
			// The operator's procedure ends with the finalizers: the Application is gone.
			w.kube.edit(func() { delete(w.kube.objects, attachmentPath) })
			w.attachment("released resources_gone")
			w.want(w.send("bob", http.MethodPost, capacities, bobsAttachment, 5), 202, "")
		}},
	}
	if len(rows) != 12 {
		t.Fatalf("%d rows, and the table of the design has 12", len(rows))
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) { row.test(newAttachmentWorld(t)) })
	}
}

// To an agent whose profile declares 2026-12-24 only, an attachment does not exist, while it
// has one that is ready: lists, operations and a replay hide it, and it is there again afterwards.
func TestAttachmentHidden(t *testing.T) {
	w := newAttachmentWorld(t)
	w.policy("alice", `{"kinds":{"namespace":{},"attachment":{}}}`)
	accepted := w.readyAttachment() // beside team-a, which alice has
	w.hiddenFromAFormerVersion("attachment", createAttachment, rotation(2), accepted, "redis.orders")
	if a := w.attachment("ready observed"); a.capacity()["connection"] == nil {
		t.Errorf("seen again: %s", a.raw)
	}
}

// The kind attachment is in the table: an agent whose policy names it finds it and can request
// one, and to an agent whose policy does not, it is a kind that it may not have.
func TestAttachmentIsOffered(t *testing.T) {
	if capacity.Lookup("attachment") != capacity.Attachment {
		t.Fatal("the table of kinds lacks the kind attachment")
	}
	if _, err := capacity.ParsePolicy([]byte(mayAttach)); err != nil {
		t.Errorf("a policy that names the kind: %v", err)
	}
	w := newRedisWorld(t)
	if kinds := w.get("alice", "/v1/kinds"); kindOf(kinds, "attachment") != nil || kindOf(kinds, "redis") == nil {
		t.Errorf("the kinds of a policy without it: %s", kinds.raw)
	}
	asked, unknown := w.send("alice", http.MethodPost, capacities, createAttachment, 1), w.send("alice", http.MethodPost, capacities, strings.Replace(createAttachment, `"attachment"`, `"nosuchkind"`, 1), 1)
	w.want(asked, 403, "forbidden")
	if asked.raw != unknown.raw {
		t.Errorf("an attachment is answered\n%sand a kind that does not exist\n%s", asked.raw, unknown.raw)
	}
	w.wantWrites(0)

	w = newAttachmentWorld(t)
	offered := kindOf(w.get("alice", "/v1/kinds"), "attachment")
	if offered == nil || offered["attachable"] != nil {
		t.Fatalf("the kinds of a policy with it: %v", offered)
	}
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	w.once()
}
