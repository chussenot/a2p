package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// twoFormats is Terraform in a later a2p, whose files of format 2 have a directory of their own.
type twoFormats struct{ runplane.Module }

func (m twoFormats) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Format = 2
	return d
}

func (m twoFormats) File(o runplane.Order) string {
	if o.Format == 2 {
		return "platform/two/" + o.Name + ".json"
	}
	return m.Module.File(o)
}

// newer is a server of a later a2p on the systems of this one.
func (w *world) newer() *Server {
	w.t.Helper()
	added = append(added, func(project *gitlab.Project, cluster *kube.Client) runplane.Module {
		return twoFormats{terraform.New(project, cluster)}
	})
	defer func() { added = nil }()
	return w.start()
}

const teamAInTwo = "platform/two/team-a.json"

// createInTwo makes a request for team-a whose file has format 2, which nothing asks a server for yet, and
// that no server has delivered.
func (w *world) createInTwo() {
	w.t.Helper()
	w.gitlab.set(func(r *http.Request) int {
		if r.Method == http.MethodPost {
			return 500
		}
		return 0
	}, nil)
	w.want(w.create("alice", 1), 503, "outcome_unknown")
	w.exec("UPDATE capacity SET format = 2")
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
	recorded := func() string { return w.seen() + " " + w.query("SELECT coalesce(observation::text, '') FROM capacity") }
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

	w.createInTwo()
	leavesAlone("requested awaiting_merge")
	by(newer, func() { w.deliver(1); w.observe() })
	leavesAlone("requested awaiting_merge")
	w.gitlab.merge(1)
	if _, there := w.gitlab.files[teamAInTwo]; !there {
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
	w.createInTwo()
	w.deliver(1)
	w.gitlab.merge(1)
	w.kube.provision(w.id("alice"), "500m", "512Mi", "5")
	w.wantPhase("ready observed")
	w.restore()
	w.taken()
	if got := w.query("SELECT concat_ws(' ', name, module, format) FROM capacity"); got != "team-a terraform 2" {
		t.Errorf("the import recorded %q", got)
	}
	w.wantPhase("ready observed")
	w.gitlab.edit(func() { w.gitlab.files[teamAFile] = w.gitlab.files[teamAInTwo] })
	if left := w.taken().Left; !slices.ContainsFunc(left, func(s string) bool {
		return strings.Contains(s, "main has two files of it, and "+teamAInTwo+" is not looked at")
	}) {
		t.Errorf("two files: %q", left)
	}
}
