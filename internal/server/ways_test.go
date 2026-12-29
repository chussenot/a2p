package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// laterFormat is Terraform in a later a2p, whose files of format 3 are those of the first in a directory of their own.
type laterFormat struct{ runplane.Module }

func (m laterFormat) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Format = 3
	return d
}

func (m laterFormat) File(o runplane.Order) string {
	if o.Format == 3 {
		return "platform/three/" + o.Name + ".json"
	}
	return m.Module.File(o)
}

// newer is a server of a later a2p on the systems of this one.
func (w *world) newer() *Server {
	w.t.Helper()
	added = append(added, func(project *gitlab.Project, cluster *kube.Client) runplane.Module {
		return laterFormat{terraform.New(project, cluster)}
	})
	defer func() { added = nil }()
	return w.start()
}

const teamAInThree = "platform/three/team-a.json"

// createInThree makes a request for team-a whose file has format 3, which nothing asks a server for yet, and
// that no server has delivered.
func (w *world) createInThree() {
	w.t.Helper()
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			return 500
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.exec("UPDATE capacity SET format = 3")
	w.gitlab.set(nil, nil)
}

// Two servers of different versions work on one database, and the older one cannot read what the newer made.
func TestTwoVersions(t *testing.T) {
	w := newWorld(t)
	older, newer := w.server, w.newer()
	by := func(s *Server, f func()) {
		t.Helper()
		w.server = s
		f()
		w.server = older
	}
	recorded := func() string {
		return w.seen() + " " + w.query("SELECT concat_ws(' ', observation_number, observation_failures, observation_error, observation) FROM capacity")
	}
	// leavesAlone fails when the older one does anything with the Capacity, whatever is due.
	leavesAlone := func(phase string) {
		t.Helper()
		before, writes := recorded(), w.writes()
		w.exec("UPDATE request SET next_attempt_at = NULL, lease_until = NULL")
		w.deliver(0)
		w.follow()
		w.observe()
		if after := recorded(); after != before {
			t.Fatalf("the older server recorded %s, before %s", after, before)
		}
		for _, a := range []reply{w.create("alice", 90), w.change("alice", 91), w.release("alice", 92), w.create("bob", 93)} {
			w.want(a, 503, "upstream_unavailable")
			if a.header.Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
		}
		w.wantWrites(writes)
		if a := w.get("alice", teamA); a.status != 200 || a.phase() != phase || a.capacity()["provisioner"] != "terraform" || strings.Contains(a.raw, `"source":""`) {
			t.Fatalf("the older server answers %s", a.raw)
		}
	}

	w.createInThree()
	leavesAlone("requested awaiting_merge")
	by(newer, func() { w.deliver(1); w.observe() })
	leavesAlone("requested awaiting_merge")
	// The older one is the first to see that the owner refused it, and that it is open again: GitLab alone says so.
	for _, turn := range [][2]string{{"closed", "rejected closed_without_merge ended"}, {"opened", "requested awaiting_merge"}} {
		w.gitlab.edit(func() { w.gitlab.requests[0].state = turn[0] })
		w.follow()
		if got := w.seen(); got != turn[1] {
			t.Errorf("the older server recorded %q of a request that is %s", got, turn[0])
		}
		if got := w.query("SELECT string_agg(DISTINCT c->>'source', ' ') FROM capacity, jsonb_array_elements(observation->'conditions') AS c"); got != "gitlab" {
			t.Errorf("it names %q as the source", got)
		}
	}
	leavesAlone("requested awaiting_merge")
	w.gitlab.merge(1)
	if _, there := w.gitlab.files[teamAInThree]; !there {
		t.Fatalf("the files are %v", w.gitlab.files)
	}
	w.follow() // the older one is the first to see the merge
	leavesAlone("requested awaiting_merge")
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	by(newer, func() { w.follow(); w.wantPhase("ready observed") })
	leavesAlone("ready observed")
	by(newer, func() {
		w.want(w.release("alice", 2), 202, "")
		w.gitlab.merge(2)
		w.follow()
		w.kube.remove()
		w.observe()
	})
	if got := w.seen(); got != "released resources_gone ended" {
		t.Errorf("after the release: %s", got)
	}
	// Its name is free, for a Capacity that the older one makes and the newer one reads.
	w.want(w.create("alice", 3), 202, "")
	w.gitlab.merge(3)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	by(newer, func() { w.follow(); w.wantPhase("ready observed") })
	if got := w.query("SELECT module || ' ' || format FROM capacity WHERE ended_at IS NULL"); got != "terraform 1" {
		t.Errorf("the way of the last one is %s", got)
	}
}

// A Capacity that a server recorded before a2p had formats works like any other.
func TestCapacityWithoutAWay(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 1), 202, "")
	w.exec("UPDATE capacity SET module = NULL, format = NULL")
	w.gitlab.merge(1)
	w.follow()
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.want(w.change("alice", 2), 202, "")
	w.gitlab.merge(2)
	w.kube.provision(w.id("alice"), "1", "1Gi", "5")
	w.follow()
	w.wantPhase("ready observed")
	w.want(w.release("alice", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.kube.remove()
	w.wantSeen("released resources_gone ended", "succeeded, succeeded, succeeded")
}

// The import records the way that a file shows, and does not choose between two files.
func TestImportOfFormats(t *testing.T) {
	w := newWorld(t)
	w.backup()
	w.server = w.newer()
	w.createInThree()
	w.deliver(1)
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.restore()
	w.taken()
	if got := w.query("SELECT concat_ws(' ', name, module, format) FROM capacity"); got != "team-a terraform 3" {
		t.Errorf("the import recorded %q", got)
	}
	w.wantPhase("ready observed")
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = w.gitlab.files[teamAInThree] })
	if left := w.taken().Left; !slices.ContainsFunc(left, func(s string) bool {
		return strings.Contains(s, "main has two files of it, and "+teamAInThree+" is not looked at")
	}) {
		t.Errorf("two files: %q", left)
	}
}

// ran is the execution of the oldest request, with the status of that.
func (w *world) ran() string {
	w.t.Helper()
	return w.query(`SELECT concat_ws(' ', status, run_id, ltrim(run_revision, '0'), run_url, to_char(run_began_at AT TIME ZONE 'UTC', 'HH24:MI:SS'), to_char(run_ended_at AT TIME ZONE 'UTC', '"to" HH24:MI:SS'))
		FROM request ORDER BY created_at LIMIT 1`)
}

func (w *world) wantRan(want string) {
	w.t.Helper()
	w.observe()
	if got := w.ran(); got != want {
		w.t.Fatalf("the execution is %q, want %q", got, want)
	}
}

// A pipeline fails, the owner runs another one, and then others merge.
func TestExecutionByAPipeline(t *testing.T) {
	w := newWorld(t)
	page := func(n int) string { return fmt.Sprintf("%s/root/a2p/-/pipelines/%d", w.gitlab.URL, n) }
	w.want(w.create("alice", 1), 202, "")
	w.wantRan("submitted")
	w.gitlab.edit(func() { w.gitlab.apply = "running" })
	w.gitlab.merge(1) // commit 2
	w.follow()
	w.wantRan("merged 1 2 " + page(1) + " 10:01:00")
	if requests, _ := w.past("alice", ""); requests[0]["execution"] != nil {
		t.Errorf("an agent reads an execution that it did not before: %v", requests[0])
	}
	w.gitlab.edit(func() { w.gitlab.pipelines[0].job = "failed" })
	w.wantRan("failed 1 2 " + page(1) + " 10:01:00 to 10:01:30")
	w.gitlab.edit(func() {
		w.gitlab.pipelines = append(w.gitlab.pipelines, fakePipeline{id: 2, commit: w.gitlab.head, job: "running"})
	})
	w.wantRan("failed 2 2 " + page(2) + " 10:02:00")
	if requests, _ := w.past("alice", ""); requests[0]["execution"].(map[string]any)["pipeline"] != 1.0 {
		t.Errorf("an agent reads another execution than before: %v", requests[0])
	}
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	const done = "succeeded 2 2 "
	w.wantRan(done + page(2) + " 10:02:00") // all is there while the job still runs
	w.gitlab.edit(func() { w.gitlab.pipelines[1].job = "success" })
	w.wantRan(done + page(2) + " 10:02:00 to 10:02:30")
	concluded := "SELECT string_agg(concat_ws(' ', type, data->>'pipeline', data->>'run_id', ltrim(data->>'run_revision', '0'), data->>'run_ended_at'), ', ' ORDER BY id) FROM event WHERE type IN ('request.failed', 'request.succeeded')"
	if got := w.query(concluded); got != "request.failed 1 1 2 2026-12-24T10:01:30Z, request.succeeded 2 2 2" {
		t.Errorf("the events are %s", got)
	}

	w.gitlab.edit(func() { w.gitlab.apply = "success" })
	events := w.query("SELECT count(*)::text FROM event WHERE capacity_uid = (SELECT uid FROM capacity WHERE name = 'team-a')")
	for i := range 10 {
		w.want(w.send("bob", http.MethodPost, capacities, with(fmt.Sprintf("team-%d", i), small), 2+i), 202, "")
		w.gitlab.merge(2 + i)
	}
	w.follow()
	w.wantRan(done + page(2) + " 10:02:00 to 10:02:30")
	if after := w.query("SELECT count(*)::text FROM event WHERE capacity_uid = (SELECT uid FROM capacity WHERE name = 'team-a')"); after != events {
		t.Errorf("%s events, before the merges of others %s", after, events)
	}
}

// deployed is an entry of an Application's history: the commit of this number, synchronised as many minutes after nine.
func deployed(commit int) string {
	return fmt.Sprintf(`{"revision":%q,"deployStartedAt":"2026-12-24T09:%02d:00Z","deployedAt":"2026-12-24T09:%02d:05Z"},`, sha(commit), commit, commit)
}

// What Crossplane reconciles and what a chart installs are both applied by an operation of Argo CD.
func TestExecutionByAnOperation(t *testing.T) {
	for name, tt := range map[string]struct {
		argo argo
		want string
	}{
		"of a commit before": {argo{compared: 1, phase: "Succeeded", operation: 1, began: `"2026-12-24T10:00:00Z"`}, "merged"},
		"not begun":          {argo{compared: 2, own: "OutOfSync", phase: "Succeeded", operation: 1, began: `"2026-12-24T10:00:00Z"`}, "merged"},
		"under way":          {argo{compared: 3, own: "OutOfSync", phase: "Running", operation: 2, began: `"2026-12-24T10:00:00Z"`}, "merged 2T10:00:00Z 2 10:00:00"},
		"tried again":        {argo{compared: 3, own: "OutOfSync", phase: "Running", operation: 2, began: `"2026-12-24T10:00:00Z"`, ended: `"2026-12-24T10:00:05Z"`}, "merged 2T10:00:00Z 2 10:00:00"},
		"failed": {argo{compared: 2, own: "OutOfSync", phase: "Failed", operation: 2, began: `"2026-12-24T10:00:00Z"`, ended: `"2026-12-24T10:00:05Z"`},
			"failed 2T10:00:00Z 2 10:00:00 to 10:00:05"},
		"done": {argo{compared: 3, own: "Synced", phase: "Succeeded", operation: 3, began: `"2026-12-24T10:00:00Z"`, ended: `"2026-12-24T10:00:05Z"`},
			"succeeded 3T10:00:00Z 3 10:00:00 to 10:00:05"},
		"nothing to do for the commit": {argo{compared: 3, own: "Synced", phase: "Succeeded", operation: 1, began: `"2026-12-24T10:00:00Z"`}, "succeeded 3 3"},
		"done, and then one for others failed": {argo{compared: 3, own: "Synced", phase: "Failed", operation: 3, began: `"2026-12-24T10:00:00Z"`, ended: `"2026-12-24T10:00:05Z"`,
			history: deployed(1) + deployed(2)}, "succeeded 2T09:02:00Z 2 09:02:00 to 09:02:05"},
		"done, while one for others runs": {argo{compared: 3, own: "Synced", phase: "Running", operation: 3, began: `"2026-12-24T10:00:00Z"`, history: deployed(2)},
			"succeeded 2T09:02:00Z 2 09:02:00 to 09:02:05"},
		"done by the one under way": {argo{compared: 3, own: "Synced", phase: "Running", operation: 3, began: `"2026-12-24T10:00:00Z"`, history: deployed(1)},
			"succeeded 3T10:00:00Z 3 10:00:00"},
	} {
		t.Run(name, func(t *testing.T) {
			tt.argo.history = "[" + strings.TrimSuffix(tt.argo.history, ",") + "]"
			w := newGroupWorld(t)
			w.want(w.send("alice", http.MethodPost, capacities, createGroup, 1), 202, "")
			w.gitlab.merge(1) // commit 2
			w.gitlab.edit(func() { w.gitlab.head = 3 })
			w.follow()
			w.argo(tt.argo)
			if strings.HasPrefix(tt.want, "succeeded") {
				w.crossplane("Data team", 1, 1, "True", "True")
			}
			w.observe()
			// Its id is the revision and the time.
			got := strings.ReplaceAll(strings.ReplaceAll(w.ran(), " 2026-12-24T", "T"), strings.Repeat("0", 39), "")
			if got != tt.want {
				t.Errorf("the execution is %q, want %q", got, tt.want)
			}
			if a := w.get("alice", data+"/history"); strings.Contains(a.raw, `"execution"`) {
				t.Errorf("an agent reads what it did not before: %s", a.raw)
			}
		})
	}
}
