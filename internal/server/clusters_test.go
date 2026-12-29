package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
)

// inOther has the placement local-b in the cluster other.
var inOther = strings.Replace(localB, `"name":"local-b"`, `"name":"local-b","cluster":"other"`, 1)

// newClustersWorld is a placement world with local-b in another cluster, which it returns. redis.x is there, and
// namespace.team-a in the cluster of the server.
func newClustersWorld(t *testing.T) (*world, *fakeKube) {
	t.Helper()
	declare(t, former...)
	w, other := newWorld(t), newFakeKube(t)
	if err := os.WriteFile(w.path("other-ca"), certificateOf(other.Server), 0o600); err != nil {
		t.Fatal(err)
	}
	w.config = strings.Replace(w.config, `"database"`, fmt.Sprintf(`"clusters":{"other":{"url":%q,"ca_file":%q,"token_file":%q}},"database"`, other.URL, w.path("other-ca"), w.path("kube")), 1)
	w.offers(inOther, tinyInB+","+attachmentInB)
	w.policy("alice", mayTinyInB)
	w.ready()
	w.want(w.send("alice", http.MethodPost, capacities, createTiny, 2), 202, "")
	w.gitlab.merge(2)
	w.follow()
	here := w.kube
	w.kube = other
	w.installedIn("local-b", 3)
	w.kube = here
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
	other.fail(0)
	w.observe()
	phase(redisX, "ready observed")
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
