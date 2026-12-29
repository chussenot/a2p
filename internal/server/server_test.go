package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

func TestConfig(t *testing.T) {
	w := newWorld(t)
	for name, edit := range map[string][2]string{
		"unknown field":          {`"listen"`, `"listens":1,"listen"`},
		"other case":             {`"listen"`, `"Listen"`},
		"missing field":          {`"username":"a2p-server",`, ``},
		"no project":             {`"project_id":7`, `"project_id":0`},
		"token file":             {w.path("gitlab"), w.path("absent")},
		"empty token file":       {w.path("gitlab"), os.DevNull},
		"public without TLS":     {"127.0.0.1:0", "0.0.0.0:0"},
		"every address":          {"127.0.0.1:0", ":8080"},
		"half a TLS":             {`"listen"`, `"tls":{"key_file":"x"},"listen"`},
		"public_url with a path": {"https://a2p.example", "https://a2p.example/x"},
		"public_url without TLS": {"https://a2p.example", "http://a2p.example"},
		"agents":                 {`"listen"`, `"agents":[{"name":"alice"}],"listen"`},
		"no database":            {w.database.ServerFile, ``},
		"not JSON":               {`{"listen"`, `"listen"`},
		"twice":                  {`"}}`, `"}} {}`},
		"metrics for agents":     {`"listen"`, `"metrics_listen":"127.0.0.1:0","listen"`},
		"metrics without a port": {`"listen"`, `"metrics_listen":"127.0.0.1","listen"`},
		"metadata of a cloud":    {`"listen"`, `"agent_profile_networks":["10.0.0.0/8","169.0.0.0/8"],"listen"`},
		"every network":          {`"listen"`, `"agent_profile_networks":["::/0"],"listen"`},
		"address in a network":   {`"listen"`, `"agent_profile_networks":["10.0.0.1/8"],"listen"`},
		"no day of the token":    {`"username"`, `"token_expires_file":"` + w.path("gitlab") + `","username"`},
		"kubernetes without TLS": {`"kubernetes":{"url":"https`, `"kubernetes":{"url":"http`},
		"cluster without TLS":    {`"listen"`, `"clusters":{"other":{"url":"http://x","ca_file":"` + w.path("ca") + `","token_file":"` + w.path("kube") + `"}},"listen"`},
		"cluster without a file": {`"listen"`, `"clusters":{"other":{"url":"https://x","ca_file":"` + w.path("ca") + `"}},"listen"`},
		"cluster not listed":     {`"listen"`, `"placements":[{"name":"far","provider":"kubernetes","cluster":"other","environment":"development"}],"listen"`},
		"cluster of a2p":         {`"listen"`, `"clusters":{"other":{"url":"` + w.kube.URL + `","ca_file":"` + w.path("ca") + `","token_file":"` + w.path("kube") + `"}},"listen"`},
		"cluster without a name": {`"listen"`, `"clusters":{"":{"url":"https://x","ca_file":"` + w.path("ca") + `","token_file":"` + w.path("kube") + `"}},"listen"`},
	} {
		if !strings.Contains(w.config, edit[0]) {
			t.Fatalf("%s: the configuration has no %s", name, edit[0])
		}
		file := w.path("wrong.json")
		if err := os.WriteFile(file, []byte(strings.Replace(w.config, edit[0], edit[1], 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadConfig(file)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		wanted := map[string]string{"agents": "a2p agent import", "no database": "database.url_file is missing", "token file": w.path("absent"),
			"metrics for agents": "metrics_listen", "metrics without a port": "metrics_listen", "no day of the token": "gitlab.token_expires_file",
			"kubernetes without TLS": "kubernetes.url: ", "cluster without TLS": "clusters.other.url", "cluster without a file": "clusters.other.token_file",
			"cluster not listed": `placement "far": clusters has no "other"`, "cluster without a name": "clusters: ", "cluster of a2p": "clusters.other.url is that of kubernetes",
			"metadata of a cloud": "agent_profile_networks: 169.0.0.0/8", "every network": "agent_profile_networks", "address in a network": "agent_profile_networks"}
		if !strings.Contains(err.Error(), wanted[name]) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHealth(t *testing.T) {
	w := newWorld(t)
	get := func(path string) reply { return send(w.server, httptest.NewRequest(http.MethodGet, path, nil)) }
	if a := get("/readyz"); a.status != 200 || a.body["database"] != "ok" || a.body["gitlab"] != "ok" || a.body["kubernetes"] != "ok" {
		t.Errorf("readyz: %d %s", a.status, a.raw)
	}
	w.gitlab.Close()
	calls := w.kube.calls
	if a := get("/readyz"); a.status != 200 || w.kube.calls != calls {
		t.Errorf("the check was not reused: %d", a.status)
	}
	w.server.readyAt = time.Time{}
	if a := get("/readyz"); a.status != 503 || a.body["gitlab"] != "unavailable" || a.body["kubernetes"] != "ok" {
		t.Errorf("readyz without GitLab: %d %s", a.status, a.raw)
	}
	for _, path := range []string{"/healthz", "/servez"} {
		if a := get(path); a.status != 200 {
			t.Errorf("%s without GitLab: %d", path, a.status)
		}
	}
	w.server.stopping.Store(true)
	if a := get("/servez"); a.status != 503 {
		t.Errorf("servez of a server that stops: %d", a.status)
	}
	// What a failover leaves behind: it answers, and accepts no request.
	storetest.Exec(t, w.database.URL, "ALTER DATABASE "+strings.TrimPrefix(w.database.URL.Path, "/")+" SET default_transaction_read_only = on")
	w.server = w.start()
	if a := get("/servez"); a.status != 503 || a.raw != "{\"status\":\"unavailable\"}\n" {
		t.Errorf("servez with a database that is read-only: %d %q", a.status, a.raw)
	}
}

func TestDiscovery(t *testing.T) {
	w := newWorld(t)
	a := send(w.server, httptest.NewRequest(http.MethodGet, "/.well-known/ucp", nil))
	if a.status != 200 || !strings.Contains(a.raw, `"https://a2p.example/v1"`) || !strings.Contains(a.header.Get("Cache-Control"), "public") {
		t.Errorf("%d %v %s", a.status, a.header, a.raw)
	}
}

// Nothing is called before the agent is known.
func TestAuthentication(t *testing.T) {
	w := newWorld(t)
	for name, tt := range map[string]struct {
		edit   func(*http.Request)
		status int
		code   string
	}{
		"no token":            {func(r *http.Request) { r.Header.Del("Authorization") }, 401, "unauthorized"},
		"unknown token":       {func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }, 401, "unauthorized"},
		"digest as the token": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+digestOf("token-alice")) }, 401, "unauthorized"},
		"basic":               {func(r *http.Request) { r.SetBasicAuth("alice", "token-alice") }, 401, "unauthorized"},
		"no profile":          {func(r *http.Request) { r.Header.Del("UCP-Agent") }, 400, ""},
		"another's profile":   {func(r *http.Request) { r.Header.Set("UCP-Agent", `profile="`+profiles.URL+`/bob"`) }, 403, "forbidden"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			body := ""
			if method == http.MethodPost {
				body = createA
			}
			r := requestOf("alice", method, capacities, body, key(1))
			tt.edit(r)
			a := send(w.server, r)
			if a.status != tt.status || tt.code != "" && a.code() != tt.code {
				t.Errorf("%s: %d %s", name, a.status, a.raw)
			}
			if tt.status == 401 && a.header.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s: no WWW-Authenticate", name)
			}
		}
	}
	if w.gitlab.calls != 0 || w.kube.calls != 0 {
		t.Errorf("%d calls to GitLab and %d to Kubernetes", w.gitlab.calls, w.kube.calls)
	}
	a := w.get("old", capacities)
	w.want(a, 200, "capabilities_incompatible")
	if envelope := a.body["ucp"].(map[string]any); envelope["status"] != "error" || len(envelope["capabilities"].(map[string]any)) != 0 {
		t.Errorf("envelope: %s", a.raw)
	}
	w.want(w.get("alice", capacities), 200, "")
}

func TestRoutes(t *testing.T) {
	w := newWorld(t)
	for _, tt := range []struct {
		method, path string
		status       int
		allow        string
	}{
		{"DELETE", teamA, 405, "GET, PUT"},
		{"GET", teamA + "/release", 405, "POST"},
		{"POST", teamA + "/history", 405, "GET"},
		{"POST", "/v1/kinds", 405, "GET"},
		{"POST", "/.well-known/ucp", 405, "GET, HEAD"},
		{"GET", "/", 404, ""},
		{"GET", "/v1", 404, ""},
		{"GET", "/v1/capacities/", 404, ""},
		{"GET", "/v1//capacities", 404, ""},
		{"GET", "/v1/capacities/../kinds", 404, ""},
		{"GET", teamA + "/other", 404, ""},
		// The registry is managed by the command line only.
		{"GET", "/v1/agents", 404, ""},
		{"POST", "/v1/agents", 404, ""},
		{"POST", "/v1/agents/alice/suspend", 404, ""},
		{"PUT", "/v1/policies/alice", 404, ""},
		{"GET", "/v1/admin", 404, ""},
		{"GET", "/admin", 404, ""},
		{"GET", "/agents", 404, ""},
	} {
		a := send(w.server, requestOf("alice", tt.method, tt.path, "", key(1)))
		if a.status != tt.status || a.header.Get("Allow") != tt.allow || a.code() == "" {
			t.Errorf("%s %s: %d, Allow %q: %s", tt.method, tt.path, a.status, a.header.Get("Allow"), a.raw)
		}
	}
	w.wantWrites(0)
}

func TestRequestID(t *testing.T) {
	w := newWorld(t)
	w.kube.fail(500)
	w.want(w.create("alice", 1), 503, "upstream_unavailable")
	r := requestOf("alice", http.MethodPost, capacities, createA, key(1))
	r.Header.Set("Request-Id", "abc-123")
	if a := send(w.server, r); a.header.Get("Request-Id") != "abc-123" {
		t.Errorf("Request-Id: %q", a.header.Get("Request-Id"))
	}
	n := 0
	for _, message := range []string{"kubernetes", "write", "request"} {
		for _, line := range w.logs.lines(t, message) {
			if line["request_id"] == "abc-123" {
				n++
			}
		}
	}
	if n != 5 { // three resources, the audit line and the request
		t.Errorf("%d lines have the id: %s", n, w.logs)
	}
	last := w.logs.lines(t, "request")[1]
	if last["method"] != "POST" || last["route"] != "/v1/capacities" || last["status"] != 503.0 || last["agent"] != "alice" || last["time"] == nil || last["duration_ms"] == nil || last["level"] != "INFO" {
		t.Errorf("the line of the request: %v", last)
	}
	for _, id := range []string{"", "a b", "a\"b", strings.Repeat("a", 129)} {
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.Header.Set("Request-Id", id)
		if got := send(w.server, r).header.Get("Request-Id"); got == id || got == "" {
			t.Errorf("%q was answered with %q", id, got)
		}
	}
}

func TestPanic(t *testing.T) {
	w := newWorld(t)
	w.server.modules = panicking(t)
	w.want(w.create("alice", 1), 500, "internal_error")
	if len(w.logs.lines(t, "panic")) != 1 {
		t.Error("the panic is not logged")
	}
}

func TestSlowUpstream(t *testing.T) {
	w := newWorld(t)
	w.want(w.create("alice", 9), 202, "")
	w.server.requestLimit = 200 * time.Millisecond
	free := make(chan struct{})
	defer close(free)
	w.gitlab.set(func(*http.Request) int { <-free; return 500 }, nil)
	w.want(w.get("alice", teamA), 200, "") // which does not ask it
	// The second waits for the first, and does not wait longer than itself.
	done := make(chan reply, 2)
	for i := range 2 {
		go func() { done <- w.create("alice", i) }()
	}
	for range 2 {
		w.want(<-done, 503, "upstream_unavailable")
	}
}

// serving runs the server on a real port.
func (w *world) serving(ctx context.Context) (address string, ended chan error) {
	w.t.Helper()
	ended = make(chan error, 1)
	go func() { ended <- w.server.Run(ctx) }()
	for range 200 {
		if lines := w.logs.lines(w.t, "listening"); len(lines) > 0 {
			return lines[0]["address"].(string), ended
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatal("the server does not listen")
	return "", nil
}

func TestStop(t *testing.T) {
	for _, cutOff := range []bool{false, true} {
		w := newWorld(t)
		if cutOff {
			w.server.stopLimit = 50 * time.Millisecond
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		address, ended := w.serving(ctx)
		reached, free := make(chan struct{}), make(chan struct{})
		w.gitlab.set(func(r *http.Request) int {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merge_requests") {
				close(reached)
				<-free
			}
			return 0
		}, nil)
		status := make(chan int, 1)
		go func() {
			r := requestOf("alice", http.MethodPost, capacities, createA, key(1))
			r.RequestURI, r.URL.Scheme, r.URL.Host = "", "http", address
			resp, err := http.DefaultClient.Do(r)
			if err != nil {
				status <- 0
				return
			}
			_ = resp.Body.Close()
			status <- resp.StatusCode
		}()
		<-reached
		cancel()
		if cutOff {
			if err := <-ended; err == nil {
				t.Error("a request was cut off, and the server says nothing")
			}
			close(free)
			<-status
			continue
		}
		for { // until the port is closed
			conn, err := net.Dial("tcp", address)
			if err != nil {
				break
			}
			_ = conn.Close()
			time.Sleep(time.Millisecond)
		}
		close(free)
		if got := <-status; got != http.StatusAccepted {
			t.Errorf("the request under way got %d", got)
		}
		if err := <-ended; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
}

func TestSlowClient(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	address, _ := w.serving(ctx)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	start := time.Now()
	_ = conn.SetReadDeadline(start.Add(8 * time.Second))
	for err == nil { // the server may say why before it closes
		_, err = bufio.NewReader(conn).ReadByte()
	}
	if waited := time.Since(start); errors.Is(err, os.ErrDeadlineExceeded) || waited < 4*time.Second {
		t.Errorf("closed after %v: %v", waited, err)
	}
}

func TestListenFailure(t *testing.T) {
	w := newWorld(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	w.server.config.Listen = taken.Addr().String()
	if err := w.server.Run(context.Background()); err == nil {
		t.Error("the port is taken, and the server says nothing")
	}
	w.server.config.TLS = &TLS{w.path("absent"), w.path("absent")}
	if err := w.server.Run(context.Background()); err == nil {
		t.Error("there is no certificate, and the server says nothing")
	}
}

func TestTLS(t *testing.T) {
	w := newWorld(t)
	pair := profiles.TLS.Certificates[0]
	private, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{"cert": {Type: "CERTIFICATE", Bytes: pair.Certificate[0]}, "key": {Type: "PRIVATE KEY", Bytes: private}} {
		if err := os.WriteFile(w.path(name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.server.config.TLS = &TLS{w.path("cert"), w.path("key")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	address, _ := w.serving(ctx)
	pool := x509.NewCertPool()
	pool.AddCert(profiles.Certificate())
	for highest, want := range map[uint16]bool{tls.VersionTLS12: false, tls.VersionTLS13: true} {
		conn, err := tls.Dial("tcp", address, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12, MaxVersion: highest})
		if (err == nil) != want {
			t.Errorf("TLS %x: %v", highest, err)
		}
		if err == nil {
			_ = conn.Close()
		}
	}
}

// Neither a token nor a key gets out, whatever happens.
func TestSecrets(t *testing.T) {
	w := newWorld(t)
	var answers strings.Builder
	keep := func(a reply) { answers.WriteString(a.raw + fmt.Sprint(a.header)) }
	keep(w.create("alice", 1))
	keep(w.change("alice", 1))
	for _, status := range []int{401, 500, cut} {
		w.gitlab.set(func(*http.Request) int { return status }, nil)
		keep(w.get("alice", teamA))
		keep(w.release("alice", 2))
	}
	w.gitlab.set(nil, nil)
	w.kube.fail(403)
	keep(w.create("bob", 3))
	token, err := store.RotateToken(t.Context(), w.admin, "alice", 0)
	if err != nil {
		t.Fatal(err)
	}
	r := requestOf("alice", http.MethodGet, capacities, "", "")
	r.Header.Set("Authorization", "Bearer "+token)
	keep(send(w.server, r))
	w.server.database.Close() // its errors are logged too
	w.want(send(w.server, r), 503, "upstream_unavailable")
	password, _ := w.database.URL.User.Password()
	written, _ := json.Marshal(w.gitlab.requests[0].description + fmt.Sprint(w.gitlab.branches) +
		w.query("SELECT string_agg(r::text, ' ') FROM request r") + w.query("SELECT string_agg(e::text, ' ') FROM event e"))
	for _, secret := range []string{"token-alice", "token-bob", digestOf("token-alice"), token, digestOf(token), password, "gitlab-secret", "kube-secret", key(1), key(2), key(3), "Bearer", "details of GitLab", "search="} {
		for name, text := range map[string]string{"answer": answers.String(), "log": w.logs.String(), "merge request or commit": string(written)} {
			if strings.Contains(text, secret) {
				t.Errorf("an %s has %q", name, secret)
			}
		}
	}
	if lines := w.logs.lines(t, "upstream"); len(lines) == 0 || !strings.Contains(fmt.Sprint(lines[0]["error"]), "GET /api/v4/projects/7/merge_requests: 401") {
		t.Errorf("the failed call is not logged: %v", lines)
	}
}

// The limits of the specification, in requirement "Bounded work", "Graceful stop" and "Health
// and readiness".
func TestLimits(t *testing.T) {
	s := newWorld(t).server
	h := s.httpServer()
	for name, limit := range map[string][2]time.Duration{
		"header":    {h.ReadHeaderTimeout, 5 * time.Second},
		"request":   {h.ReadTimeout, 15 * time.Second},
		"answer":    {h.WriteTimeout, 60 * time.Second},
		"idle":      {h.IdleTimeout, 120 * time.Second},
		"work":      {s.requestLimit, 45 * time.Second},
		"database":  {s.databaseLimit, 10 * time.Second},
		"stop":      {s.stopLimit, 50 * time.Second},
		"readiness": {readyFor, 5 * time.Second},
	} {
		if limit[0] != limit[1] {
			t.Errorf("%s: %v, want %v", name, limit[0], limit[1])
		}
	}
}

// Only a server that listens on loopback fetches a profile from it.
func TestProfileOnAPrivateAddress(t *testing.T) {
	w := newWorld(t)
	w.config = strings.Replace(w.config, `"127.0.0.1:0"`, `"0.0.0.0:0","tls":{"certificate_file":"x","key_file":"y"}`, 1)
	w.server = w.start()
	w.want(w.get("alice", capacities), 424, "profile_unreachable")
}

func TestSilenceAndRefusalOfKubernetes(t *testing.T) {
	w := newWorld(t)
	w.ready()
	for status, message := range map[int]string{500: "Kubernetes did not answer.", 401: "Kubernetes refused the server's request."} {
		w.kube.fail(status)
		w.observe()
		if a := w.get("alice", teamA); a.phase() != "unknown kubernetes_unavailable" || !strings.Contains(a.raw, message) {
			t.Errorf("%d: %s", status, a.raw)
		}
	}
}
