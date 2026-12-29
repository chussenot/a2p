package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
)

// in puts the placement of a configuration in the cluster other, which knows gives the server.
func in(placement string) string {
	return strings.Replace(placement, `"provider"`, `"cluster":"other","provider"`, 1)
}

var inOther = in(localB)

func (w *world) knows(other *fakeKube) {
	w.t.Helper()
	if err := os.WriteFile(w.path("other-ca"), certificateOf(other.Server), 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.config = strings.Replace(w.config, `"database"`, fmt.Sprintf(`"clusters":{"other":{"url":%q,"ca_file":%q,"token_file":%q}},"database"`, other.URL, w.path("other-ca"), w.path("kube")), 1)
}

// inside lets a function change what the other cluster has as it does with that of the server.
func (w *world) inside(other *fakeKube, change func()) {
	here := w.kube
	w.kube = other
	change()
	w.kube = here
}

// newClustersWorld is a placement world with local-b in another cluster, which it returns. redis.x is there, and
// namespace.team-a in the cluster of the server.
func newClustersWorld(t *testing.T) (*world, *fakeKube) {
	t.Helper()
	declare(t, former...)
	w, other := newWorld(t), newFakeKube(t)
	w.knows(other)
	w.offers(inOther, tinyInB+","+attachmentInB)
	w.policy("alice", mayTinyInB)
	w.ready()
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.inside(other, func() { w.installedIn("local-b", 3) })
	return w, other
}

func TestEachInItsCluster(t *testing.T) {
	w, other := newClustersWorld(t)
	phase := func(url, want string) {
		t.Helper()
		if a := w.get("alice", url); a.phase() != want || strings.Contains(a.raw, "other") {
			t.Errorf("%s: phase %q, want %q: %s", url, a.phase(), want, a.raw)
		}
	}
	seen := func() string { return w.query("SELECT observed_at::text FROM capacity WHERE kind = 'namespace'") }
	ready := func(status int, state string) {
		t.Helper()
		w.server.readyAt = time.Time{}
		a := send(w.server, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if a.status != status || a.body["kubernetes"] != "ok" || a.body["kubernetes/other"] != state {
			t.Errorf("readyz: %d %s", a.status, a.raw)
		}
	}
	w.observe()
	phase(redisX, "ready observed")
	phase(teamA, "ready observed")
	ready(200, "ok")
	for _, path := range w.kube.seen {
		if strings.Contains(path, "redis-x") || strings.Contains(path, parentOfB) {
			t.Errorf("the cluster of the server was asked for %s", path)
		}
	}
	for _, path := range other.seen {
		if strings.Contains(path, "team-a") {
			t.Errorf("the other cluster was asked for %s", path)
		}
	}

	// Who waits for the other cluster takes nothing of the first one, and the other way round.
	w.exec("UPDATE capacity SET next_observation_at = now()")
	for cluster, want := range map[string]string{"": "namespace", "other": "redis"} {
		calls := len(other.seen)
		if found, err := w.server.observeNext(t.Context(), cluster); !found || err != nil {
			t.Fatal(found, err)
		}
		if found, err := w.server.observeNext(t.Context(), cluster); found || err != nil {
			t.Errorf("the cluster %q has more than the %s, %v", cluster, want, err)
		}
		if asked := len(other.seen) != calls; asked != (cluster == "other") {
			t.Errorf("looking at what is in %q asked the other cluster: %v", cluster, asked)
		}
	}

	other.fail(503)
	before := seen()
	w.observe()
	phase(redisX, "unknown kubernetes_unavailable")
	phase(teamA, "ready observed")
	if seen() == before {
		t.Error("nobody looked at the namespace while the other cluster was silent")
	}
	ready(503, "unavailable")
	if a := send(w.server, httptest.NewRequest(http.MethodGet, "/servez", nil)); a.status != 200 {
		t.Errorf("servez: %d", a.status)
	}
	// Whether a name is free there, nobody can say. A release needs only GitLab.
	w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createTiny, `"x"`, `"new"`, 1), 9), 503, "upstream_unavailable")
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 10), 202, "")
	other.fail(0)
	w.observe()
	phase(redisX, "ready observed")
}

// The configuration gave a placement another cluster before its first Capacity, and one server still runs with the
// former one: there, nothing of the Capacity exists.
func TestServerWithFormerClusters(t *testing.T) {
	declare(t, former...)
	w, other := newWorld(t), newFakeKube(t)
	w.offers(localB, tinyInB+","+attachmentInB)
	w.policy("alice", mayTinyInB)
	w.ready()
	late := w.server
	w.knows(other)
	w.offers(inOther, tinyInB+","+attachmentInB)
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	w.inside(other, func() { w.installedIn("local-b", 3) })
	w.observe()
	current := w.server

	w.server = late
	writes := w.writes()
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 3), 503, "upstream_unavailable")
	w.wantWrites(writes)
	w.server = current
	w.want(w.send("alice", http.MethodPost, redisX+"/release", "", 3), 202, "")
	w.gitlab.merge(3)
	w.follow()
	w.delivers(applicationPath(parentOfB), "", w.gitlab.head, "")
	seen := func() string { return w.query("SELECT observation_number::text FROM capacity WHERE kind = 'redis'") }
	before := seen()
	w.server = late
	w.observe()
	if seen() != before {
		t.Errorf("the server that looks elsewhere made it %q", w.get("alice", redisX).phase())
	}
	w.server = current
	w.observe()
	if a := w.get("alice", redisX); seen() == before || !strings.HasPrefix(a.phase(), "releasing ") {
		t.Errorf("the other one found it %q", a.phase())
	}
}

// An attachment is in the cluster of its service, and so is the namespace that it writes into.
func TestNamespaceInAnotherCluster(t *testing.T) {
	w, _ := newClustersWorld(t)
	writes, recorded := w.writes(), w.query("SELECT count(*)::text FROM request")
	w.refusedAt(w.send("alice", http.MethodPost, capacities, attach("x", "redis.x", "team-a", "cache"), 7), "namespace", "the service cannot be used from this namespace, which is in another cluster")
	w.wantWrites(writes)
	if after := w.query("SELECT count(*)::text FROM request"); after != recorded {
		t.Errorf("%s requests, before %s", after, recorded)
	}
	// One of the cluster of the server is as before.
	w.owns("alice", "redis", "small", capacity.Parameters{"plan": "small"})
	w.want(w.send("alice", http.MethodPost, capacities, attach("y", "redis.small", "team-a", "cache"), 8), 202, "")
}

// So is an access, whose pods the identity provider of its placement must know. What a cloud has is read where its
// Crossplane is, and whose the namespace of an access is, where its pods are.
func TestCloudInAnotherCluster(t *testing.T) {
	const (
		charts = `"project":"a2p-eu","repository":"http://gitlab.gitlab.svc/root/a2p.git","revision":"` + v1 + `"`
		pool   = `"audience":"//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters/providers/a2p-dev"`
		far    = `,{"name":"far","provider":"kubernetes","cluster":"other","environment":"development"}`
		aws    = `"account":"123456789012","region":"eu-west-1"`
		gcp    = `"account":"a2p-dev","region":"europe-west1"`
	)
	application := applicationPath("a2p-acc-x")
	for module, tt := range map[string]struct{ provider, where, member, storage, access, reads string }{
		"terraform-aws":  {"aws", aws, "", `,"settings":{"root_module":1,"expire_noncurrent_days":30}`, `,"settings":{"root_module":1}`, "/api/v1/namespaces/a2p-ns-team-far"},
		"terraform-gcp":  {"gcp", gcp, `,"terraform-gcp":{` + pool + `}`, `,"settings":{"root_module":1,"expire_noncurrent_days":30,"soft_delete_days":7}`, `,"settings":{"root_module":1}`, "/api/v1/namespaces/a2p-ns-team-far"},
		"crossplane-aws": {"aws", aws, `,"crossplane-aws":{` + charts + `}`, `,"settings":{"expire_noncurrent_days":30}`, "", application},
		"crossplane-gcp": {"gcp", gcp, `,"crossplane-gcp":{` + charts + `,` + pool + `,"number":"123456789012"}`, `,"settings":{"expire_noncurrent_days":30,"soft_delete_days":7}`, "", application},
	} {
		t.Run(module, func(t *testing.T) {
			w, other := newCloudWorld(t), newFakeKube(t)
			w.knows(other)
			w.offers(`{"name":"eu","provider":"`+tt.provider+`","cluster":"other",`+tt.where+`,"residency":"eu","environment":"development"`+tt.member+`}`+far,
				`{"kind":"object-storage","plan":"standard","module":"`+module+`","placements":["eu"],"description":"Private"`+tt.storage+`},`+
					`{"kind":"access","module":"`+module+`","placements":["eu"]`+tt.access+`},`+strings.Replace(namespaceWithState, `"local"`, `"far"`, 1))
			w.policy("alice", strings.Replace(mayStore, `"local","aws-eu"`, `"far","eu"`, 1))
			w.stored()
			writes := w.writes()
			w.refusedAt(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-a", "encoder", "read-only"), 2), "namespace", "the service cannot be used from this namespace, which is in another cluster")
			w.wantWrites(writes)

			w.want(w.send("alice", http.MethodPost, capacities, strings.Replace(createA, "team-a", "team-far", 1), 3), 202, "")
			w.gitlab.merge(2)
			w.follow()
			w.want(w.send("alice", http.MethodPost, capacities, grant("x", "object-storage.stems", "team-far", "encoder", "read-only"), 4), 202, "")
			w.gitlab.merge(3)
			w.follow()
			w.observe()
			if !slices.Contains(other.seen, tt.reads) {
				t.Errorf("the other cluster was not asked for %s, but for %v", tt.reads, other.seen)
			}
			for _, path := range w.kube.seen {
				if strings.Contains(path, "stems") || strings.Contains(path, "a2p-acc-x") || strings.Contains(path, "team-far") {
					t.Errorf("the cluster of the server was asked for %s", path)
				}
			}
		})
	}
}
