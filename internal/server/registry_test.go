package server

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/store"
)

// relay stands between a server and PostgreSQL, to stop the latter for one test alone.
type relay struct {
	t       *testing.T
	target  string
	address string

	mu       sync.Mutex
	listener net.Listener
	conns    []net.Conn
	silent   bool // accept, and never answer
	commit   int  // what to do with the next COMMIT, see cutCommit
}

const (
	loseCommit = iota + 1
	loseAnswer
)

// cutCommit closes the connection at the next COMMIT, before or after PostgreSQL gets it.
func (r *relay) cutCommit(arrives bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.commit = loseCommit; arrives {
		r.commit = loseAnswer
	}
}

// forward copies what a server sends.
func (r *relay) forward(to, from net.Conn) {
	defer func() { _ = to.Close() }()
	buffer := make([]byte, 64<<10)
	for {
		n, err := from.Read(buffer)
		if err != nil {
			return
		}
		r.mu.Lock()
		what := 0
		if bytes.Contains(buffer[:n], []byte("commit\x00")) {
			what, r.commit = r.commit, 0
		}
		r.mu.Unlock()
		if what != 0 {
			_ = from.Close()
		}
		if what == loseCommit {
			return
		}
		if _, err := to.Write(buffer[:n]); err != nil {
			return
		}
		if what == loseAnswer {
			time.Sleep(200 * time.Millisecond) // for PostgreSQL to finish
			return
		}
	}
}

func (r *relay) start(silent bool) {
	r.t.Helper()
	address := r.address
	if address == "" {
		address = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		r.t.Fatal(err)
	}
	r.mu.Lock()
	r.listener, r.address, r.silent = listener, listener.Addr().String(), silent
	r.mu.Unlock()
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			r.mu.Lock()
			r.conns = append(r.conns, from)
			r.mu.Unlock()
			if silent {
				continue
			}
			to, err := net.Dial("tcp", r.target)
			if err != nil {
				_ = from.Close()
				continue
			}
			r.mu.Lock()
			r.conns = append(r.conns, to)
			r.mu.Unlock()
			go r.forward(to, from)
			go func() { _, _ = io.Copy(from, to); _ = from.Close() }()
		}
	}()
}

func (r *relay) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.listener.Close()
	for _, c := range r.conns {
		_ = c.Close()
	}
	r.conns = nil
}

// newRelayedWorld is a world whose server reaches the database through the relay.
func newRelayedWorld(t *testing.T) (*world, *relay) {
	t.Helper()
	w := newWorld(t)
	r := &relay{t: t, target: w.database.URL.Host}
	r.start(false)
	t.Cleanup(r.stop)
	content, err := os.ReadFile(w.database.ServerFile)
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	address.Host = r.address
	if err := os.WriteFile(w.path("relayed.url"), []byte(address.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	w.config = strings.Replace(w.config, w.database.ServerFile, w.path("relayed.url"), 1)
	w.server = w.start()
	return w, r
}

func TestDatabaseStopped(t *testing.T) {
	w, database := newRelayedWorld(t)
	w.want(w.create("alice", 1), 202, "")
	ready := func() reply {
		w.server.readyAt = time.Time{}
		return send(w.server, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	}
	serves := func() int {
		w.server.servesAt = time.Time{}
		return send(w.server, httptest.NewRequest(http.MethodGet, "/servez", nil)).status
	}
	for name, silent := range map[string]bool{"stopped": false, "silent": true} {
		t.Run(name, func(t *testing.T) {
			w.server.databaseLimit = 10 * time.Second
			w.want(w.get("alice", teamA), 200, "")
			if a := ready(); a.status != 200 || a.body["database"] != "ok" {
				t.Errorf("readyz: %d %s", a.status, a.raw)
			}
			database.stop()
			if silent {
				database.start(true)
				w.server.databaseLimit = 200 * time.Millisecond
			}
			gitlab, kube := w.gitlab.calls, w.kube.calls
			start := time.Now()
			for _, agent := range []string{"alice", "nobody"} { // whatever the token
				a := w.get(agent, teamA)
				w.want(a, 503, "upstream_unavailable")
				if a.header.Get("Retry-After") == "" {
					t.Error("no Retry-After")
				}
				w.want(w.create(agent, 2), 503, "upstream_unavailable")
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("four answers took %v", took)
			}
			if w.gitlab.calls != gitlab || w.kube.calls != kube {
				t.Error("GitLab or Kubernetes was called")
			}
			if a := ready(); a.status != 503 || a.body["database"] != "unavailable" || a.body["gitlab"] != "ok" || a.body["kubernetes"] != "ok" {
				t.Errorf("readyz without the database: %d %s", a.status, a.raw)
			}
			if a := send(w.server, httptest.NewRequest(http.MethodGet, "/healthz", nil)); a.status != 200 {
				t.Errorf("healthz without the database: %d", a.status)
			}
			if status := serves(); status != 503 {
				t.Errorf("servez without the database: %d", status)
			}

			if silent {
				database.stop()
			}
			database.start(false)
			w.server.databaseLimit = 10 * time.Second
			w.want(w.get("alice", teamA), 200, "")
			if a := ready(); a.status != 200 || a.body["database"] != "ok" {
				t.Errorf("readyz with the database back: %d %s", a.status, a.raw)
			}
			if status := serves(); status != 200 {
				t.Errorf("servez with the database back: %d", status)
			}
		})
	}
}

// What an administrator changes counts from the very next request, on every server.
func TestRegistryChanges(t *testing.T) {
	w := newWorld(t)
	w.ready()
	servers := []*Server{w.server, w.start()}
	with := func(token, method, path, body string, k int) *http.Request {
		r := requestOf("alice", method, path, body, key(k))
		r.Header.Set("Authorization", "Bearer "+token)
		return r
	}
	// both wants the same answer from the two servers, to a read and to a write.
	both := func(token string, status int, code string) {
		t.Helper()
		calls, writes := w.gitlab.calls, w.writes()
		for _, s := range servers {
			w.want(send(s, with(token, http.MethodGet, teamA, "", 0)), status, code)
			if status != 200 {
				w.want(send(s, with(token, http.MethodPut, teamA, bigger, 9)), status, code)
			}
		}
		if status != 200 && w.gitlab.calls != calls || w.writes() != writes {
			t.Error("GitLab was called for a refused agent")
		}
	}
	rotate := func(overlap time.Duration) string {
		t.Helper()
		token, err := store.RotateToken(t.Context(), w.admin, "alice", overlap)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	first := "token-alice"
	both(first, 200, "")
	w.status("alice", store.Suspended)
	both(first, 403, "forbidden")
	if a := send(w.server, with(first, http.MethodGet, teamA, "", 0)); !strings.Contains(a.raw, "This agent is suspended.") {
		t.Errorf("suspended: %s", a.raw)
	}
	w.status("alice", store.Active)
	both(first, 200, "")

	second := rotate(0)
	both(first, 401, "unauthorized")
	both(second, 200, "")
	third := rotate(time.Hour)
	both(second, 200, "")
	both(third, 200, "")
	r, err := store.InspectAgent(t.Context(), w.admin, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeToken(t.Context(), w.admin, "alice", r.Credentials[1].ID); err != nil {
		t.Fatal(err)
	}
	both(second, 401, "unauthorized")
	both(third, 200, "")

	w.policy("alice", `{"kinds":{"namespace":{"max":{"cpu_millicores":700}}}}`)
	for _, s := range servers {
		a := send(s, with(third, http.MethodPut, teamA, bigger, 10))
		w.want(a, 200, "limit_exceeded")
		if !strings.Contains(a.raw, "700") {
			t.Errorf("the limit is not named: %s", a.raw)
		}
	}
	profile := "https://elsewhere.example/"
	if _, err := store.UpdateAgent(t.Context(), w.admin, "alice", store.AgentChanges{Profile: &profile}); err != nil {
		t.Fatal(err)
	}
	both(third, 403, "forbidden") // the header names the former profile

	w.status("alice", store.Revoked)
	both(third, 401, "unauthorized")
	w.wantWrites(2) // her Capacity is as it was
	if len(w.gitlab.files) != 1 {
		t.Errorf("files on main: %v", w.gitlab.files)
	}
}

// An agent reads why it gets no more of a kind, and keeps what it has.
func TestMostOfAKind(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.policy("alice", `{"kinds":{"namespace":{"max_capacities":1},"cache":{}}}`)
	a := w.send("alice", http.MethodPost, capacities, strings.Replace(createA, "team-a", "team-b", 1), 2)
	w.want(a, 200, "limit_exceeded")
	if !strings.Contains(a.raw, "You may have 1 of the kind namespace at a time.") {
		t.Errorf("the limit is not named: %s", a.raw)
	}
	w.wantWrites(2) // those of the first
	w.want(w.change("alice", 3), 202, "")
}
