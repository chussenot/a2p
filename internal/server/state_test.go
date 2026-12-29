package server

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/ucp"
)

// What an operator offers so that each new namespace has a Terraform state of its own.
const (
	namespaceWithState = `{"kind":"namespace","module":"terraform","placements":["local"],"settings":{"root_module":1}}`
	teamAWithState     = "capacity/terraform/local/namespace/team-a.json"
)

// provisions is what Terraform makes for team-a, whichever file it has: the first format does not look at the id.
func (w *world) provisions(cpu, memory, pods string) {
	w.t.Helper()
	uid := w.query("SELECT uid FROM capacity WHERE name = 'team-a' AND ended_at IS NULL")
	w.kube.provision(w.id("alice"), cpu, memory, pods)
	w.kube.edit(func() {
		w.kube.objects[namespacePath] = strings.Replace(w.kube.objects[namespacePath], `"annotations":{`, `"annotations":{"a2p.chussenot.github.io/uid":"`+uid+`",`, 1)
	})
}

// whatDiffers are ids and times, which are never the same twice.
var whatDiffers = regexp.MustCompile(`(cap|agt|req)-[0-9a-f]{32}|[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z|127\.0\.0\.1:[0-9]+`)

// The life of a namespace, as its agent reads it, is the same with both files. Only the owner sees which one it is.
func TestNamespaceOfBothFormats(t *testing.T) {
	declare(t, ucp.Versions...)
	life := func(offerings, file, other string) (said []string) {
		w := newWorld(t)
		w.offers("", offerings)
		w.policy("alice", mayAttach)
		w.owns("alice", "redis", "orders", capacity.Parameters{"plan": "small"})
		reads := func(phase string) {
			t.Helper()
			w.wantPhase(phase)
			said = append(said, whatDiffers.ReplaceAllString(w.get("alice", teamA).raw, "*"))
		}
		on := func(there bool) {
			t.Helper()
			if (w.gitlab.files[file] != "") != there || w.gitlab.files[other] != "" {
				t.Fatalf("the files are %v", w.gitlab.files)
			}
		}
		w.want(w.create("alice", 1), 202, "")
		reads("requested awaiting_merge")
		w.gitlab.merge(1)
		on(true)
		w.follow()
		w.provisions("500m", "512Mi", "5")
		reads("ready observed")
		w.kube.edit(func() {
			w.kube.objects[quotaPath] = strings.Replace(w.kube.objects[quotaPath], `"pods":"5"`, `"pods":"9"`, 1)
		})
		reads("drifted differs_from_main") // at once, though the last document says that all matches
		w.provisions("500m", "512Mi", "5")

		w.want(w.change("alice", 2), 202, "")
		w.gitlab.merge(2)
		on(true)
		w.follow()
		w.provisions("1", "1Gi", "5")
		reads("ready observed")
		w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 3), 202, "")
		w.want(w.release("alice", 4), 200, "in_use")
		w.gitlab.edit(func() { w.gitlab.requests[2].state = "closed" })
		w.follow()

		w.want(w.release("alice", 5), 202, "")
		w.gitlab.merge(4)
		on(false)
		w.follow()
		reads("releasing awaiting_provider")
		w.kube.remove()
		w.observe()
		return append(said, w.query("SELECT string_agg(concat_ws(' ', action, status, run_id), ', ' ORDER BY created_at) FROM request WHERE capacity_uid = (SELECT uid FROM capacity WHERE name = 'team-a')"),
			w.query("SELECT phase || ' ' || reason FROM capacity WHERE name = 'team-a'"))
	}
	first, second := life("", teamAFile, teamAWithState), life(namespaceWithState, teamAWithState, teamAFile)
	for i := range first {
		if first[i] != second[i] {
			t.Errorf("answer %d:\n%s\n%s", i, first[i], second[i])
		}
	}
	if last := second[len(second)-1]; last != "released resources_gone" {
		t.Errorf("at the end it is %s", last)
	}
}

// A name is that of one namespace, whatever file it has, and each keeps the file that it was made with.
func TestNameOfBothFormats(t *testing.T) {
	w := newWorld(t)
	w.ready() // of the first format
	w.offers("", namespaceWithState)
	w.want(w.create("bob", 2), 200, "name_unavailable")
	w.want(w.change("alice", 3), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.wantPhase("ready observed")
	w.want(w.release("alice", 4), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.kube.remove()
	w.wantPhase("released resources_gone")

	w.want(w.create("alice", 5), 202, "")
	w.gitlab.merge(4)
	w.follow()
	w.provisions("500m", "512Mi", "5")
	w.wantPhase("ready observed")
	if w.gitlab.files[teamAFile] != "" || w.gitlab.files[teamAWithState] == "" {
		t.Fatalf("the files are %v", w.gitlab.files)
	}
	// Without the offering, what was made with it lives on.
	w.offers("", "")
	w.want(w.create("bob", 6), 200, "name_unavailable")
	w.want(w.change("alice", 7), 202, "")
	w.gitlab.merge(5)
	w.follow()
	w.provisions("1", "1Gi", "5")
	w.wantPhase("ready observed")
	if w.gitlab.files[teamAFile] != "" || !strings.Contains(w.gitlab.files[teamAWithState], `"cpu_millicores": 1000`) {
		t.Fatalf("the files are %v", w.gitlab.files)
	}
	w.want(w.release("alice", 8), 202, "")
	w.gitlab.merge(6)
	w.follow()
	w.kube.remove()
	w.wantPhase("released resources_gone")

	// The place of the second format had another one before: nothing that Terraform still says of that one counts.
	w.want(w.create("alice", 9), 202, "")
	w.gitlab.merge(7)
	w.follow()
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.want(w.release("alice", 10), 202, "")
	w.gitlab.merge(8)
	w.follow()
	w.kube.remove()
	w.wantPhase("released resources_gone")
	w.offers("", namespaceWithState)
	w.want(w.create("bob", 11), 202, "")
}

// What a job says of one namespace says nothing of another, and a file that nobody can read is that of one.
func TestExecutionWithAState(t *testing.T) {
	w := newWorld(t)
	w.offers("", namespaceWithState)
	w.gitlab.edit(func() { w.gitlab.files["capacity/terraform/local/namespace/team-b.json"] = "{}" })
	w.want(w.send("bob", http.MethodPost, capacities, with("team-b", small), 1), 200, "name_unavailable")
	w.gitlab.edit(func() { w.gitlab.apply = "failed" })
	w.want(w.create("alice", 2), 202, "")
	w.gitlab.merge(1)
	w.follow()
	w.wantPhase("failed execution_failed")
	if a := w.get("alice", teamA); !strings.Contains(a.raw, "Pipeline 1 did not apply it: exceeded quota") {
		t.Errorf("the agent reads %s", a.raw)
	}
	w.provisions("500m", "512Mi", "5")
	w.kube.edit(func() { delete(w.kube.objects, quotaPath) })
	w.wantPhase("failed partially_applied")
	// A document of another schema: the job ended, and nobody knows how.
	w.gitlab.edit(func() {
		w.gitlab.pipelines[0].document = strings.Replace(w.gitlab.pipelines[0].document, `"schema":1`, `"schema":2`, 1)
	})
	w.wantPhase("unknown execution_unknown")
	if !strings.Contains(w.logs.String(), "the document has schema 2") {
		t.Error("the log does not say why")
	}
	// Without the right to read it, a2p does not know more than before.
	w.gitlab.set(func(r *http.Request) int {
		if strings.Contains(r.URL.Path, "/artifacts/") {
			return 403
		}
		return 0
	}, nil)
	w.wantPhase("unknown execution_unknown")
	if failures := w.query("SELECT observation_failures::text FROM capacity WHERE name = 'team-a'"); failures == "0" {
		t.Error("the observation did not fail")
	}
}

// An attachment to a Capacity that only a newer a2p can read is not refused for good, and not made.
func TestAttachmentToWhatIsUnreadable(t *testing.T) {
	declare(t, ucp.Versions...)
	w := newWorld(t)
	w.ready()
	w.policy("alice", mayAttach)
	w.owns("alice", "redis", "orders", capacity.Parameters{"plan": "small"})
	w.exec("UPDATE capacity SET format = 3 WHERE name = 'team-a'")
	writes := w.writes()
	w.want(w.send("alice", http.MethodPost, capacities, createAttachment, 2), 503, "upstream_unavailable")
	w.wantWrites(writes)
}
