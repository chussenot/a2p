package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
)

const (
	redisOrders = capacities + "/redis.orders"
	// What an agent reads of a reference that is refused, whatever the cause.
	notYourService   = "service must name a Capacity of yours that is merged and has no release under way"
	notYourNamespace = "namespace must name a Capacity of yours that is merged and has no release under way"
	inUseByX         = "These attachments name it: attachment.x. Release them first."
)

// attach is the body of the creation of an attachment.
func attach(name, service, namespace, alias string) string {
	return fmt.Sprintf(`{"kind":"attachment","name":%q,"parameters":{"service":%q,"namespace":%q,"alias":%q,"rotation":1}}`, name, service, namespace, alias)
}

// refusedAt fails unless the answer is one invalid_parameters, at this parameter, with this text.
func (w *world) refusedAt(a reply, parameter, content string) {
	w.t.Helper()
	w.want(a, 200, "invalid_parameters")
	if m := a.message(); len(a.body["messages"].([]any)) != 1 || m["path"] != "$.parameters."+parameter || m["content"] != content || m["severity"] != "recoverable" {
		w.t.Fatalf("want one refusal of %s, %q: %s", parameter, content, a.raw)
	}
}

// inUse fails unless the answer is in_use, recoverable, with this text.
func (w *world) inUse(a reply, content string) {
	w.t.Helper()
	w.want(a, 200, "in_use")
	if m := a.message(); m["content"] != content || m["severity"] != "recoverable" || m["path"] != nil {
		w.t.Fatalf("in_use says %s", a.raw)
	}
}

// requests is how many requests the registry has.
func (w *world) requests() string {
	w.t.Helper()
	return w.query("SELECT count(*)::text FROM request")
}

// reads counts the calls to GitLab for the files of main from now on, by path.
func (w *world) reads() map[string]int {
	read := map[string]int{}
	w.gitlab.set(func(r *http.Request) int {
		if name, ok := strings.CutPrefix(r.URL.Path, "/api/v4/projects/7/repository/files/"); ok && r.URL.Query().Get("ref") == "main" {
			read[strings.TrimSuffix(name, "/raw")]++ // under the lock of the fake
		}
		return 0
	}, nil)
	return read
}

// An attachment joins Capacities of one agent: with two agents, what one names of the other
// is refused as what does not exist, at the first parameter alone, and nothing is written.
func TestReferencesOfAnotherAgent(t *testing.T) {
	w := newAttachmentWorld(t)
	before := w.requests()
	for _, tt := range []struct {
		name, service, namespace string
		parameter, content       string
	}{
		{"service of another agent", "redis.orders", "team-b", "service", notYourService},
		{"service that does not exist", "redis.nothing", "team-b", "service", notYourService},
		{"namespace of another agent", "redis.stock", "team-a", "namespace", notYourNamespace},
		{"namespace that does not exist", "redis.stock", "nothing", "namespace", notYourNamespace},
		{"both of another agent", "redis.orders", "team-a", "service", notYourService},
	} {
		a := w.send("bob", http.MethodPost, capacities, attach("x", tt.service, tt.namespace, "cache"), 1)
		w.refusedAt(a, tt.parameter, tt.content)
		for _, said := range []string{"orders", "team-a", "alice", w.id("alice"), "exist"} {
			if tt.service != "redis.nothing" && tt.namespace != "nothing" && strings.Contains(a.message()["content"].(string), said) {
				t.Errorf("%s: the message says %q: %s", tt.name, said, a.raw)
			}
		}
	}
	// The same answer, byte for byte, for what is another agent's and what does not exist.
	another := w.send("bob", http.MethodPost, capacities, attach("x", "redis.orders", "team-b", "cache"), 1)
	missing := w.send("bob", http.MethodPost, capacities, attach("x", "redis.orderz", "team-b", "cache"), 1)
	if another.raw != missing.raw {
		t.Errorf("the service of another agent is answered\n%sand one that does not exist\n%s", another.raw, missing.raw)
	}
	w.wantWrites(0)
	if got := w.requests(); got != before {
		t.Errorf("%s requests are recorded, there were %s", got, before)
	}
	// Each agent attaches what is its own, under the same name of nothing: x is alice's.
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 2), 202, "")
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(bobsAttachment, `"x"`, `"y"`, 1), 3), 202, "")
}

// The files of the two references are read on main once, after the policy and before the
// name's availability; a rotation and a release read neither.
func TestReferencesOnMain(t *testing.T) {
	w := newAttachmentWorld(t)
	service, namespace := capacity.Lookup("redis").Path("orders"), capacity.Lookup("namespace").Path("team-a")
	files := func() (string, string) {
		return w.gitlab.files[service], w.gitlab.files[namespace]
	}
	redis, ns := files()
	put := func(path, content string) {
		w.gitlab.edit(func() {
			if content == "" {
				delete(w.gitlab.files, path)
			} else {
				w.gitlab.files[path] = content
			}
		})
	}

	// The policy comes first: a rotation above its limit, for a service that is not there.
	w.policy("alice", `{"kinds":{"attachment":{"max":{"rotation":3}},"namespace":{}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(attach("x", "redis.nothing", "team-a", "cache"), `"rotation":1`, `"rotation":4`, 1), 1), 200, "limit_exceeded")
	// From here on the policy of alice does not name redis, the kind of her service: an
	// attachment to it is accepted below, as the policy is asked for the kind of the request.
	read := w.reads()

	// A file that is not on main: the service was never merged, or was removed by hand.
	put(service, "")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, createAttachment, 1), "service", notYourService)
	if read[service] != 1 || read[namespace] != 0 {
		t.Errorf("after the refusal of the service, the files were read %v times: only the first refusal is looked for", read)
	}
	put(service, redis)
	// A file from before the registry: its owner is the name of the agent, not its id.
	former, err := capacity.Lookup("namespace").Render("team-a", "alice", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	if err != nil {
		t.Fatal(err)
	}
	put(namespace, string(former))
	w.refusedAt(w.send("alice", http.MethodPost, capacities, createAttachment, 1), "namespace", notYourNamespace)
	// A file of another agent, or one that a2p did not write, in the place of the service.
	put(namespace, ns)
	for _, content := range []string{strings.ReplaceAll(redis, w.id("alice"), w.id("bob")), "[]", `{"owner":"` + w.id("alice") + `"}`} {
		put(service, content)
		w.refusedAt(w.send("alice", http.MethodPost, capacities, createAttachment, 1), "service", notYourService)
	}
	put(service, redis)
	w.wantWrites(0)

	// The files before the name's availability: a name that bob has, for what is not alice's.
	w.want(w.send("bob", http.MethodPost, capacities, bobsAttachment, 9), 202, "")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("x", "redis.stock", "team-a", "cache"), 1), "service", notYourService)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 200, "name_unavailable")

	// Accepted: each file was read once for this request.
	clear(read)
	created := strings.Replace(createAttachment, `"x"`, `"mine"`, 1)
	w.want(w.send("alice", http.MethodPost, capacities, created, 2), 202, "")
	if read[service] != 1 || read[namespace] != 1 {
		t.Errorf("an accepted attachment read the files of what it names %v times", read)
	}
	// A replay, a rotation and a release check nothing: the references cannot change.
	clear(read)
	w.want(w.send("alice", http.MethodPost, capacities, created, 2), 202, "")
	w.gitlab.merge(2)
	put(service, "")
	put(namespace, "")
	mine := capacities + "/attachment.mine"
	w.want(w.send("alice", http.MethodPut, mine, rotation(2), 3), 202, "")
	w.gitlab.merge(3)
	w.want(w.send("alice", http.MethodPost, mine+"/release", "", 4), 202, "")
	if read[service] != 0 || read[namespace] != 0 {
		t.Errorf("a replay, a rotation and a release read the files of the references: %v", read)
	}
}

// What is not merged yet cannot be named, and what was released cannot either; a service whose
// release was rejected can.
func TestReferencesInTheRegistry(t *testing.T) {
	w := newAttachmentWorld(t)
	w.policy("alice", `{"max_open_changes":9,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	// Service not merged yet: its creation is an open merge request.
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"redis","name":"new","parameters":{"plan":"small"}}`, 1), 202, "")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("x", "redis.new", "team-a", "cache"), 2), "service", notYourService)

	// A release of the service that is submitted: its file is still on main, the registry says no.
	w.want(w.send("alice", http.MethodPost, redisOrders+"/release", "", 3), 202, "") // merge request 2
	w.refusedAt(w.send("alice", http.MethodPost, capacities, createAttachment, 2), "service", notYourService)
	// And of the namespace, by an administrator: queued, without a merge request.
	if _, err := store.ReleaseCapacity(t.Context(), w.admin, "namespace.team-a"); err != nil {
		t.Fatal(err)
	}
	w.state(2, "closed")
	w.follow()
	w.refusedAt(w.send("alice", http.MethodPost, capacities, createAttachment, 2), "namespace", notYourNamespace)
	w.deliver(1) // merge request 3
	w.state(3, "closed")
	w.follow()

	// Both releases were rejected: the attachment is accepted.
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 2), 202, "")
}

// One alias in a namespace is one Secret: a second attachment with both is refused at the
// alias, and the file of the first is not touched. The same alias in two namespaces is two.
func TestSameAliasTwice(t *testing.T) {
	w := newAttachmentWorld(t)
	w.owns("alice", "namespace", "team-c", capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5})
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	w.gitlab.merge(1)
	first := w.gitlab.files[attachmentFile]
	second := w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "cache"), 2)
	w.refusedAt(second, "alias", "alias must not be that of another attachment of yours in the same namespace")
	if w.gitlab.files[attachmentFile] != first || len(w.gitlab.requests) != 1 {
		t.Error("the refused attachment wrote something")
	}
	w.want(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-c", "cache"), 3), 202, "")
	w.want(w.send("alice", http.MethodPost, capacities, attach("z", "redis.orders", "team-a", "other"), 4), 202, "")

	// Name and alias both taken: the name comes first.
	w.want(w.send("bob", http.MethodPost, capacities, strings.Replace(bobsAttachment, `"x"`, `"taken"`, 1), 5), 202, "")
	w.want(w.send("alice", http.MethodPost, capacities, attach("taken", "redis.orders", "team-a", "cache"), 6), 200, "name_unavailable")

	// Two at the same time, with one namespace and one alias, on two servers.
	servers := []*Server{w.server, w.start()}
	for round := range 5 {
		alias := fmt.Sprint("at-once-", round)
		replies := make([]reply, 2)
		var wg sync.WaitGroup
		for i := range replies {
			wg.Go(func() {
				body := attach(fmt.Sprint("r", round, "-", i), "redis.orders", "team-a", alias)
				replies[i] = send(servers[i], requestOf("alice", http.MethodPost, capacities, body, key(100+2*round+i)))
			})
		}
		wg.Wait()
		if replies[0].status == replies[1].status {
			t.Fatalf("two attachments with one alias, together: %s and %s", replies[0].raw, replies[1].raw)
		}
		for _, a := range replies {
			if a.status != 202 {
				w.refusedAt(a, "alias", "alias must not be that of another attachment of yours in the same namespace")
			}
		}
		w.gitlab.merge(len(w.gitlab.requests)) // not to reach the limit of open changes
		w.follow()
	}
}

// What an attachment names cannot be released, from the acceptance of its creation until its
// end was observed: in_use, which names the attachment, and nothing is written.
func TestInUse(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	writes, before := w.writes(), w.requests()
	// Requested, not merged.
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), inUseByX)
	w.inUse(w.release("alice", 3), inUseByX)
	// What bob has is not in use, and what alice's attachment names is nothing of his.
	w.want(w.send("bob", http.MethodPost, redisOrders+"/release", "", 4), 200, "not_found")
	w.wantWrites(writes)
	if got := w.requests(); got != before {
		t.Errorf("%s requests are recorded, there were %s", got, before)
	}
	lines := w.logs.lines(t, "write")
	if last := lines[len(lines)-2]; last["outcome"] != "in_use" || last["capacity"] != "namespace.team-a" {
		t.Errorf("the log of the refusal: %v", last)
	}

	// Ready, then released: in use until an observation saw its end.
	w.gitlab.merge(1) // commit 2
	w.attachmentsDelivered(2, "Synced")
	w.attached(attached{phase: "Succeeded"})
	w.attachment("ready observed")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), inUseByX)
	file := w.gitlab.files[attachmentFile]
	w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 5), 202, "")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), inUseByX)
	w.gitlab.merge(2) // commit 3
	w.attachmentsDelivered(3, "")
	w.attached(attached{file: file, deleting: true, phase: "Succeeded"})
	w.attachment("releasing awaiting_provider")
	w.inUse(w.release("alice", 3), inUseByX)
	// Executed a moment ago, and no server has observed it yet; then observed, while no server
	// has read that its release was merged: the registry alone decides, and it can last.
	w.kube.edit(func() { delete(w.kube.objects, attachmentPath) })
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), inUseByX)
	w.attachment("released resources_gone")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), inUseByX)
	w.follow()
	w.observe()
	w.want(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), 202, "")
	w.want(w.release("alice", 3), 202, "")
}

// In its place among the refusals: a service in use that has an open change is
// change_in_progress, and one in use is in_use before the limit of open changes.
func TestInUseAmongTheRefusals(t *testing.T) {
	w := newAttachmentWorld(t)
	w.policy("alice", `{"max_open_changes":2,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	w.want(w.change("alice", 2), 202, "") // an open change of team-a, which the attachment names
	w.want(w.release("alice", 3), 200, "change_in_progress")
	// Two open changes, of two: in_use comes before too_many_changes, and the alias too.
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 4), inUseByX)
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "cache"), 5), "alias",
		"alias must not be that of another attachment of yours in the same namespace")
	// The limit counts the open requests of every kind: an attachment and a namespace.
	w.want(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "other"), 5), 200, "too_many_changes")
	// The creation of the attachment is rejected. GitLab is not asked for an in_use, which lasts
	// until the merge requests are read: then the attachment never was, and the service is free.
	w.state(1, "closed")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 4), inUseByX)
	w.follow()
	w.want(w.send("alice", http.MethodPost, redisOrders+"/release", "", 4), 202, "")
}

// An agent whose profile declares 2026-12-24 only has no in_use: 403 forbidden, with a content
// that says why and names no attachment, and the log has the code.
func TestInUseForAFormerVersion(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	declare(t, "2026-12-24")
	w.server = w.start()
	writes, before := w.writes(), w.requests()
	a := w.release("alice", 2)
	w.want(a, 403, "forbidden")
	if a.body["content"] != "Attachments name this Capacity: release them first. A profile that declares 2026-12-25 sees them." ||
		strings.Contains(a.raw, "attachment.") || a.body["ucp"] != nil {
		t.Errorf("for a former version: %s", a.raw)
	}
	if lines := w.logs.lines(t, "refused without a code of the negotiated version"); len(lines) != 1 || lines[0]["code"] != "in_use" || lines[0]["version"] != "2026-12-24" {
		t.Errorf("the log: %v", lines)
	}
	if lines := w.logs.lines(t, "write"); lines[len(lines)-1]["outcome"] != "in_use" || lines[len(lines)-1]["capacity"] != "namespace.team-a" {
		t.Errorf("the log of the write: %v", lines[len(lines)-1])
	}
	w.wantWrites(writes)
	if got := w.requests(); got != before {
		t.Errorf("%s requests are recorded, there were %s", got, before)
	}
	// Its open requests count for the limit whatever its version: the attachment is one.
	w.policy("alice", `{"max_open_changes":1,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"namespace","name":"team-z","parameters":`+small+`}`, 3), 200, "too_many_changes")

	declare(t, ucp.Versions...)
	w.server = w.start()
	w.inUse(w.release("alice", 2), inUseByX)
}

// A release of a service and an attachment to it, sent together to two servers: one of them
// is accepted, and the other is refused for the first.
func TestReleaseAndAttachmentCompete(t *testing.T) {
	w := newAttachmentWorld(t)
	w.policy("alice", `{"max_open_changes":50,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	servers := []*Server{w.server, w.start()}
	for round := range 8 {
		service := fmt.Sprint("s", round)
		w.owns("alice", "redis", service, capacity.Parameters{"plan": "small"})
		calls := []*http.Request{
			requestOf("alice", http.MethodPost, capacities+"/redis."+service+"/release", "", key(100+2*round)),
			requestOf("alice", http.MethodPost, capacities, attach(fmt.Sprint("x", round), "redis."+service, "team-a", fmt.Sprint("alias-", round)), key(101+2*round)),
		}
		replies := make([]reply, 2)
		var wg sync.WaitGroup
		for i := range calls {
			wg.Go(func() { replies[i] = send(servers[(i+round)%2], calls[i]) })
		}
		wg.Wait()
		released, attached := replies[0], replies[1]
		switch {
		case released.status == 202 && attached.status == 200:
			w.refusedAt(attached, "service", notYourService)
		case released.status == 200 && attached.status == 202:
			w.inUse(released, fmt.Sprintf("These attachments name it: attachment.x%d. Release them first.", round))
		default:
			t.Fatalf("round %d: the release got %s and the attachment %s", round, released.raw, attached.raw)
		}
	}
}

// A rejected attachment that the owner reopens and merges after its service ended is the
// owner's act: the references are not checked again. The attachment lives and counts for
// in_use, nothing is delivered, and it is degraded.
func TestAttachmentReopenedAfterItsServiceEnded(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "") // merge request 1
	w.state(1, "closed")
	w.follow()
	// The attachment never was: its service is released, and ends.
	w.want(w.send("alice", http.MethodPost, redisOrders+"/release", "", 2), 202, "") // merge request 2
	w.gitlab.merge(2)                                                                // commit 2
	w.follow()
	w.exec("UPDATE capacity SET ended_at = now(), phase = 'released', reason = 'resources_gone' WHERE kind = 'redis' AND name = 'orders'") // as its observation ends it
	w.want(w.get("alice", redisOrders), 200, "")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "other"), 3), "service", notYourService)

	// The owner reopens the attachment and merges it. Nobody has that name.
	w.state(1, "opened")
	w.gitlab.merge(1) // commit 3
	w.follow()
	if got := w.query("SELECT r.status || CASE WHEN c.ended_at IS NULL THEN ' living' ELSE ' ended' END FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE c.kind = 'attachment'"); got != "merged living" {
		t.Fatalf("the reopened attachment is %s", got)
	}
	// It counts for in_use.
	w.inUse(w.release("alice", 4), inUseByX)
	// Nothing is delivered: Kubernetes has no namespace of the service.
	w.attachmentsDelivered(3, "OutOfSync")
	w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: "one or more objects failed to apply (retried 5 times).", refused: `namespaces "a2p-redis-orders" not found`})
	w.says(w.attachment("degraded provider_error"), `namespaces \"a2p-redis-orders\" not found`)
	// Its release is accepted, and needs the operator: until its end is observed, the namespace is in use.
	w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 5), 202, "")
	w.inUse(w.release("alice", 4), inUseByX)
}

// The rejected release of a service, reopened and merged after an attachment to it was
// accepted, is the owner's act too: the service is removed, the attachment stays and is
// degraded, and no other attachment can name the service.
func TestReleaseOfAServiceReopened(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.send("alice", http.MethodPost, redisOrders+"/release", "", 1), 202, "") // merge request 1
	w.state(1, "closed")
	w.follow()
	// The release was rejected: the attachment is accepted, merged and delivered.
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 2), 202, "") // merge request 2
	w.gitlab.merge(2)                                                                  // commit 2
	w.attachmentsDelivered(2, "Synced")
	w.attached(attached{phase: "Succeeded"})
	w.attachment("ready observed")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 3), inUseByX)

	// The owner reopens the release and merges it: the file of the service leaves main.
	w.state(1, "opened")
	w.gitlab.merge(1) // commit 3
	w.follow()
	if _, there := w.gitlab.files[capacity.Lookup("redis").Path("orders")]; there {
		t.Fatal("the file of the service is on main")
	}
	if got := w.query("SELECT r.status FROM request r JOIN capacity c ON c.uid = r.capacity_uid WHERE c.kind = 'redis' AND c.name = 'orders' AND r.action = 'release'"); got != "merged" {
		t.Errorf("the reopened release is %s", got)
	}
	// The attachment stays, and names a service that is being removed: degraded.
	w.attached(attached{sync: "OutOfSync", health: "Missing", phase: "Failed", message: "one or more objects failed to apply (retried 5 times).", refused: `namespaces "a2p-redis-orders" not found`})
	w.says(w.attachment("degraded provider_error"), `namespaces \"a2p-redis-orders\" not found`)
	if got := w.query("SELECT count(*)::text FROM capacity WHERE kind = 'attachment' AND ended_at IS NULL"); got != "1" {
		t.Errorf("%s living attachments", got)
	}
	// Nothing else can name the service, and the namespace stays in use.
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "other"), 4), "service", notYourService)
	w.inUse(w.release("alice", 5), inUseByX)
}

// An administrator's release of what an attachment names is refused like the agent's, and
// writes nothing.
func TestAdministratorReleasesWhatIsInUse(t *testing.T) {
	w := newAttachmentWorld(t)
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 1), 202, "")
	writes, before := w.writes(), w.requests()
	for _, id := range []string{"redis.orders", "namespace.team-a"} {
		_, err := store.ReleaseCapacity(t.Context(), w.admin, id)
		if err == nil || !strings.Contains(err.Error(), id+" is in use") || !strings.Contains(err.Error(), "attachment.x") {
			t.Errorf("the release of %s: %v", id, err)
		}
	}
	w.wantWrites(writes)
	if got := w.requests(); got != before {
		t.Errorf("%s requests are recorded, there were %s", got, before)
	}
	// The attachment itself can be released, in the name of the administrator.
	w.gitlab.merge(1)
	w.follow()
	if _, err := store.ReleaseCapacity(t.Context(), w.admin, "attachment.x"); err != nil {
		t.Errorf("the release of the attachment: %v", err)
	}
}

// An attachment that the import knows by its release alone, as its creation has no record any more, can name
// anything: nothing of its agent that it could name is released, until a change says what it names.
func TestImportOfAnAttachmentWithoutItsCreation(t *testing.T) {
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", `{"max_open_changes":9,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"redis","name":"orders","parameters":{"plan":"small"}}`, 1), 202, "")
	w.want(w.create("alice", 2), 202, "")
	w.gitlab.merge(1)
	w.gitlab.merge(2)
	w.follow()
	w.backup()
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.want(w.send("alice", http.MethodPost, attachmentX+"/release", "", 4), 202, "")
	w.gitlab.edit(func() { w.gitlab.requests[2].description = "x" })
	w.state(4, "closed")
	w.follow()

	w.restore()
	w.wantLeft(w.taken(), "merge request 3: its description has no record of a request for its branch")
	const used = "These attachments name it: attachment.x. Release them first."
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 5), used)
	w.inUse(w.release("alice", 6), used)
	if _, err := store.ReleaseCapacity(t.Context(), w.admin, "namespace.team-a"); err == nil || !strings.Contains(err.Error(), "attachment.x") {
		t.Errorf("an administrator's release of what an attachment can name: %v", err)
	}
	// Another redis is not named any more once a change of the attachment has its parameters.
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"redis","name":"other","parameters":{"plan":"small"}}`, 7), 202, "")
	w.gitlab.merge(5)
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(2), 8), 202, "")
	w.follow()
	w.want(w.send("alice", http.MethodPost, capacities+"/redis.other/release", "", 9), 202, "")
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 5), used)
}

// After a restore of a backup that is older than an attachment, the import records the
// attachments of main like every Capacity, and what they name is in use again.
func TestImportRecordsAttachments(t *testing.T) {
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.policy("alice", `{"max_open_changes":9,"kinds":{"attachment":{},"redis":{},"namespace":{}}}`)
	w.want(w.send("alice", http.MethodPost, capacities, `{"kind":"redis","name":"orders","parameters":{"plan":"small"}}`, 1), 202, "")
	w.want(w.create("alice", 2), 202, "")
	w.gitlab.merge(1)
	w.gitlab.merge(2)
	w.follow()
	w.backup()
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 3), 202, "")
	w.gitlab.merge(3)
	w.want(w.send("alice", http.MethodPut, attachmentX, rotation(2), 4), 202, "")
	w.gitlab.merge(4)
	w.want(w.send("alice", http.MethodPost, capacities, attach("y", "redis.orders", "team-a", "other"), 5), 202, "") // open
	w.follow()
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 6), "These attachments name it: attachment.x, attachment.y. Release them first.")

	w.restore()
	if got := w.query("SELECT count(*)::text FROM capacity WHERE kind = 'attachment'"); got != "0" {
		t.Fatalf("the backup has %s attachments", got)
	}
	taken := w.taken()
	w.wantLeft(taken)
	recorded := strings.Join(taken.Recorded, "\n")
	for _, want := range []string{"capacity attachment.x: of alice, living", "create of attachment.x by alice, merged", "change of attachment.x by alice, merged", "create of attachment.y by alice, submitted"} {
		if !strings.Contains(recorded, want) {
			t.Errorf("the import did not record %q:\n%s", want, recorded)
		}
	}
	// Their service and their namespace are in use, for the agent and for an administrator.
	w.inUse(w.send("alice", http.MethodPost, redisOrders+"/release", "", 6), "These attachments name it: attachment.x, attachment.y. Release them first.")
	w.inUse(w.release("alice", 7), "These attachments name it: attachment.x, attachment.y. Release them first.")
	if _, err := store.ReleaseCapacity(t.Context(), w.admin, "redis.orders"); err == nil || !strings.Contains(err.Error(), "attachment.x, attachment.y") {
		t.Errorf("an administrator's release after the import: %v", err)
	}
	// And the alias of one that was imported is taken.
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("z", "redis.orders", "team-a", "cache"), 8), "alias",
		"alias must not be that of another attachment of yours in the same namespace")
}
