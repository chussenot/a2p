package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

const profileBody = `{"ucp":{"version":"2026-08-25","payment_handlers":{},"services":{},"capabilities":{
	"io.github.chussenot.platform.capacity":[{"version":"2026-12-24","spec":"https://chussenot.github.io/a2p/","schema":"https://chussenot.github.io/a2p/x.json"}]}}}`

// profiles serves the profile of each agent. It is started once: the system's certificates
// are read only once per process.
var profiles *httptest.Server

// fetched has the path of each profile that was fetched.
var fetched sync.Map

func TestMain(m *testing.M) {
	os.Exit(func() int {
		profiles = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fetched.Store(r.URL.Path, true)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/old" {
				fmt.Fprint(w, strings.ReplaceAll(profileBody, "2026-12-24", "2025-01-01"))
				return
			}
			fmt.Fprint(w, profileBody)
		}))
		defer profiles.Close()
		dir, err := os.MkdirTemp("", "a2p")
		if err != nil {
			panic(err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		file := filepath.Join(dir, "ca.pem")
		if err := os.WriteFile(file, certificateOf(profiles), 0o600); err != nil {
			panic(err)
		}
		if err := os.Setenv("SSL_CERT_FILE", file); err != nil {
			panic(err)
		}
		return m.Run()
	}())
}

func certificateOf(s *httptest.Server) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
}

const cut = -1 // instead of a status: close the connection without an answer

type fakeRequest struct {
	number                     int
	state, branch, description string
	author                     string
	created, merged            time.Time
	sha, squash                string
	plan, mergeStatus          string
}

type fakeCommit struct {
	branch, message, author, action, path, content string

	email                  string
	moreCommits, moreFiles []any
}

type fakePipeline struct {
	id, commit int
	job        string
}

// fakeGitLab keeps what the real one would, with a linear history: commit n contains every
// commit up to n.
type fakeGitLab struct {
	*httptest.Server
	mu        sync.Mutex
	head      int
	files     map[string]string
	last      map[string]int // the last commit of a path that git lists
	branches  map[string]fakeCommit
	requests  []*fakeRequest
	pipelines []fakePipeline
	apply     string // the status of the apply job of the next pipelines
	calls     int
	writes    []string
	// before and after answer a call in place of GitLab, without and with its effect.
	before, after func(*http.Request) int
}

func sha(n int) string { return fmt.Sprintf("%040d", n) }

func newFakeGitLab(t *testing.T) *fakeGitLab {
	g := &fakeGitLab{head: 1, files: map[string]string{}, last: map[string]int{}, branches: map[string]fakeCommit{}, apply: "success"}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGitLab) set(before, after func(*http.Request) int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.before, g.after = before, after
}

// on answers with status the calls with this method to a path with this end.
func on(method, end string, status int) func(*http.Request) int {
	return func(r *http.Request) int {
		if r.Method == method && strings.HasSuffix(r.URL.Path, end) {
			return status
		}
		return 0
	}
}

func (g *fakeGitLab) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	before, after := g.before, g.after
	g.calls++
	g.mu.Unlock()
	refuse := func(status int) {
		if status == cut {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		w.WriteHeader(status)
		fmt.Fprint(w, `{"message":"a body with details of GitLab"}`)
	}
	if before != nil {
		if status := before(r); status != 0 {
			refuse(status)
			return
		}
	}
	g.mu.Lock()
	status, answer := g.handle(r, body)
	g.mu.Unlock()
	if after != nil {
		if status := after(r); status != 0 {
			refuse(status)
			return
		}
	}
	if status >= 300 {
		refuse(status)
		return
	}
	w.WriteHeader(status)
	if raw, ok := answer.(string); ok {
		fmt.Fprint(w, raw)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func (g *fakeGitLab) handle(r *http.Request, body []byte) (int, any) {
	if r.Header.Get("PRIVATE-TOKEN") != "gitlab-secret" {
		return 401, nil
	}
	path, q := strings.TrimPrefix(r.URL.Path, "/api/v4/projects/7"), r.URL.Query()
	if r.Method == http.MethodPost {
		g.writes = append(g.writes, path)
	}
	switch {
	case path == "/repository/commits" && r.Method == http.MethodPost:
		return g.commit(body)
	case path == "/merge_requests" && r.Method == http.MethodPost:
		return g.open(body)
	case r.Method != http.MethodGet:
		return 403, nil
	case path == "/repository/commits":
		if n := g.last[q.Get("path")]; n > 0 {
			return 200, []any{map[string]any{"id": sha(n)}}
		}
		return 200, []any{}
	case path == "/repository/commits/main":
		return 200, map[string]any{"id": sha(g.head)}
	case path == "/repository/compare":
		c, ok := g.branches[q.Get("to")]
		if !ok || q.Get("from") != "main" {
			return 404, nil
		}
		file := map[string]any{"old_path": c.path, "new_path": c.path, "new_file": c.action == "create", "deleted_file": c.action == "delete"}
		commit := map[string]any{"message": c.message}
		return 200, map[string]any{"commits": append([]any{commit}, c.moreCommits...), "diffs": append([]any{file}, c.moreFiles...)}
	case strings.HasPrefix(path, "/repository/files/"):
		name := strings.TrimSuffix(strings.TrimPrefix(path, "/repository/files/"), "/raw")
		content, ok := g.files[name]
		if c, branch := g.branches[q.Get("ref")]; branch {
			content, ok = c.content, c.path == name
		}
		if !ok {
			return 404, nil
		}
		return 200, content
	case path == "/repository/tree":
		entries := []any{map[string]any{"name": "README.md", "type": "blob"}}
		for p := range g.files {
			if dir, name := filepath.Split(p); strings.TrimSuffix(dir, "/") == q.Get("path") {
				entries = append(entries, map[string]any{"name": name, "type": "blob"})
			}
		}
		return 200, entries
	case path == "/repository/merge_base":
		a, _ := strconv.Atoi(q["refs[]"][0])
		b, _ := strconv.Atoi(q["refs[]"][1])
		if max(a, b) > g.head {
			return 400, nil
		}
		return 200, map[string]any{"id": sha(min(a, b))}
	case path == "/merge_requests":
		list := []any{}
		for _, m := range slices.Backward(g.requests) {
			if (q.Get("state") == "all" || q.Get("state") == m.state) && strings.Contains(m.description, q.Get("search")) && m.author == q.Get("author_username") {
				list = append(list, g.describe(m))
			}
		}
		return 200, list
	case strings.HasPrefix(path, "/merge_requests/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(path, "/merge_requests/"))
		return 200, g.describe(g.requests[n-1])
	case path == "/pipelines":
		list := []any{}
		for _, p := range slices.Backward(g.pipelines) {
			list = append(list, map[string]any{"id": p.id, "sha": sha(p.commit)})
		}
		return 200, list
	case strings.HasSuffix(path, "/jobs"):
		for _, p := range g.pipelines {
			if path == fmt.Sprintf("/pipelines/%d/jobs", p.id) && p.job != "" {
				return 200, []any{map[string]any{"name": applyJob, "status": p.job}}
			}
		}
		return 200, []any{}
	}
	return 404, nil
}

func (g *fakeGitLab) describe(m *fakeRequest) map[string]any {
	d := map[string]any{
		"iid": m.number, "state": m.state, "source_branch": m.branch, "target_branch": "main", "description": m.description,
		"author": map[string]any{"username": m.author}, "created_at": m.created, "merged_at": nil, "sha": m.sha,
		"squash_commit_sha": nil, "detailed_merge_status": m.mergeStatus, "head_pipeline": nil,
		"web_url": fmt.Sprintf("http://gitlab.inside.cluster/root/a2p/-/merge_requests/%d", m.number),
	}
	if m.squash != "" {
		d["squash_commit_sha"] = m.squash
	}
	if m.plan != "" {
		d["head_pipeline"] = map[string]any{"status": m.plan}
	}
	if !m.merged.IsZero() {
		d["merged_at"] = m.merged
	}
	return d
}

func (g *fakeGitLab) commit(body []byte) (int, any) {
	var c struct {
		Branch        string `json:"branch"`
		StartBranch   string `json:"start_branch"`
		CommitMessage string `json:"commit_message"`
		AuthorName    string `json:"author_name"`
		AuthorEmail   string `json:"author_email"`
		Actions       []struct {
			Action, Content string
			FilePath        string `json:"file_path"`
		}
	}
	_ = json.Unmarshal(body, &c)
	if c.Branch == "main" || c.StartBranch != "main" || len(c.Actions) != 1 {
		return 403, nil
	}
	a := c.Actions[0]
	_, there := g.files[a.FilePath]
	if _, exists := g.branches[c.Branch]; exists || there != (a.Action != "create") {
		return 400, nil
	}
	g.branches[c.Branch] = fakeCommit{
		branch: c.Branch, message: c.CommitMessage, author: c.AuthorName, email: c.AuthorEmail, action: a.Action, path: a.FilePath, content: a.Content,
	}
	return 201, map[string]any{"id": "x"}
}

func (g *fakeGitLab) open(body []byte) (int, any) {
	var m struct {
		SourceBranch string `json:"source_branch"`
		Description  string `json:"description"`
	}
	_ = json.Unmarshal(body, &m)
	if slices.ContainsFunc(g.requests, func(r *fakeRequest) bool { return r.branch == m.SourceBranch && r.state == "opened" }) {
		return 409, nil
	}
	n := len(g.requests) + 1
	g.requests = append(g.requests, &fakeRequest{
		number: n, state: "opened", branch: m.SourceBranch, description: m.Description, author: "a2p-server",
		created: time.Date(2026, 12, 24, 10, n, 0, 5e6, time.UTC), sha: "unmerged", plan: "success", mergeStatus: "mergeable",
	})
	return 201, g.describe(g.requests[n-1])
}

// merge does what the owner does, and starts a pipeline.
func (g *fakeGitLab) merge(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.requests[n-1]
	c := g.branches[m.branch]
	g.head++
	if c.action == "delete" {
		delete(g.files, c.path)
	} else {
		g.files[c.path] = c.content
	}
	g.last[c.path] = g.head
	m.state, m.merged, m.sha = "merged", m.created.Add(time.Minute), sha(g.head)
	delete(g.branches, m.branch)
	g.pipelines = append(g.pipelines, fakePipeline{len(g.pipelines) + 1, g.head, g.apply})
}

func (g *fakeGitLab) edit(f func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f()
}

// fakeKube answers with the objects of a map.
type fakeKube struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string]string
	status  int
	calls   int
}

func newFakeKube(t *testing.T) *fakeKube {
	k := &fakeKube{objects: map[string]string{"/api/v1/namespaces/default": `{}`}}
	k.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.calls++
		object, ok := k.objects[r.URL.Path]
		switch {
		case r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer kube-secret":
			w.WriteHeader(403)
		case k.status != 0:
			w.WriteHeader(k.status)
		case !ok:
			w.WriteHeader(404)
		default:
			fmt.Fprint(w, object)
		}
	}))
	t.Cleanup(k.Close)
	return k
}

func (k *fakeKube) edit(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

func (k *fakeKube) fail(status int) { k.edit(func() { k.status = status }) }

const (
	namespacePath = "/api/v1/namespaces/a2p-ns-team-a"
	quotaPath     = namespacePath + "/resourcequotas/capacity"
	limitsPath    = namespacePath + "/limitranges/defaults"
)

// provision does what Terraform does for team-a.
func (k *fakeKube) provision(owner string, cpu, memory, pods string) {
	k.edit(func() {
		k.objects[namespacePath] = fmt.Sprintf(`{"metadata":{"labels":{"app.kubernetes.io/managed-by":"terraform"},"annotations":{%q:%q}},"status":{"phase":"Active"}}`, capacity.OwnerAnnotation, owner)
		k.objects[quotaPath] = fmt.Sprintf(`{"spec":{"hard":{"requests.cpu":%q,"requests.memory":%q,"limits.memory":%q,"pods":%q}}}`, cpu, memory, memory, pods)
		k.objects[limitsPath] = `{}`
	})
}

func (k *fakeKube) remove() {
	k.edit(func() {
		for _, path := range []string{namespacePath, quotaPath, limitsPath} {
			delete(k.objects, path)
		}
	})
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// lines returns the log lines with this message.
func (l *logBuffer) lines(t *testing.T, message string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(l.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("a log line is not JSON: %s", line)
		}
		if m["msg"] == message {
			found = append(found, m)
		}
	}
	return found
}

// world is a server with its systems: fakes of GitLab and Kubernetes, and a real PostgreSQL.
type world struct {
	t        *testing.T
	gitlab   *fakeGitLab
	kube     *fakeKube
	database *storetest.Database
	admin    *pgxpool.Pool // an administrator of the registry
	dir      string
	config   string
	server   *Server
	logs     *logBuffer
}

func digestOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// newWorld has the agents alice, bob and old, whose tokens are token-<name>.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, gitlab: newFakeGitLab(t), kube: newFakeKube(t), database: storetest.New(t), dir: t.TempDir(), logs: &logBuffer{}}
	for name, content := range map[string][]byte{"gitlab": []byte("gitlab-secret\n"), "kube": []byte("kube-secret"), "ca": certificateOf(w.kube.Server)} {
		if err := os.WriteFile(filepath.Join(w.dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.config = fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":"https://a2p.example",
		"gitlab":{"url":%q,"project_id":7,"username":"a2p-server","token_file":%q},
		"kubernetes":{"url":%q,"ca_file":%q,"token_file":%q},
		"database":{"url_file":%q}}`,
		w.gitlab.URL, w.path("gitlab"), w.kube.URL, w.path("ca"), w.path("kube"), w.database.ServerFile)

	var err error
	if w.admin, err = store.OpenAdmin(t.Context(), w.database.AdminFile); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.admin.Close)
	if _, err := store.Migrate(t.Context(), w.admin); err != nil {
		t.Fatal(err)
	}
	var agents []store.FormerAgent
	for name, policy := range map[string]string{"alice": limited, "bob": unlimited, "old": unlimited} {
		agents = append(agents, store.FormerAgent{
			Name: name, Profile: profiles.URL + "/" + name, TokenSHA256: sha256.Sum256([]byte("token-" + name)), Policy: parsePolicy(t, policy),
		})
	}
	if _, err := store.ImportAgents(t.Context(), w.admin, agents); err != nil {
		t.Fatal(err)
	}
	w.server = w.start()
	return w
}

const (
	limited   = `{"kinds":{"namespace":{"max":{"cpu_millicores":1000}}}}`
	unlimited = `{"kinds":{"namespace":{}}}`
	otherKind = `{"kinds":{"cache":{}}}` // no namespace
)

func parsePolicy(t *testing.T, document string) *capacity.Policy {
	t.Helper()
	p, err := capacity.ParsePolicy([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// policy changes what an agent may request.
func (w *world) policy(agent, document string) {
	w.t.Helper()
	if _, err := store.UpdateAgent(w.t.Context(), w.admin, agent, store.AgentChanges{Policy: parsePolicy(w.t, document)}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) status(agent, status string) {
	w.t.Helper()
	if err := store.SetAgentStatus(w.t.Context(), w.admin, agent, status); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) path(name string) string { return filepath.Join(w.dir, name) }

// start returns a new server on the same systems: a restart, or a second one.
func (w *world) start() *Server {
	w.t.Helper()
	file := w.path("config.json")
	if err := os.WriteFile(file, []byte(w.config), 0o600); err != nil {
		w.t.Fatal(err)
	}
	c, err := LoadConfig(file)
	if err != nil {
		w.t.Fatal(err)
	}
	pool, err := store.Open(w.t.Context(), c.Database.URLFile)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(pool.Close)
	s, err := New(c, pool, w.logs)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

type reply struct {
	status int
	header http.Header
	raw    string
	body   map[string]any
}

// code is that of a protocol error, or of a business outcome, or "".
func (r reply) code() string {
	if code, ok := r.body["code"].(string); ok {
		return code
	}
	if messages, ok := r.body["messages"].([]any); ok {
		return messages[0].(map[string]any)["code"].(string)
	}
	return ""
}

func (r reply) message() map[string]any { return r.body["messages"].([]any)[0].(map[string]any) }

func (r reply) capacity() map[string]any {
	c, _ := r.body["capacity"].(map[string]any)
	return c
}

func (r reply) phase() string { return fmt.Sprint(r.capacity()["phase"], " ", r.capacity()["reason"]) }

func requestOf(agent, method, path, body, key string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer token-"+agent)
	r.Header.Set("UCP-Agent", fmt.Sprintf(`profile="%s/%s"`, profiles.URL, agent))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	return r
}

func send(s *Server, r *http.Request) reply {
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, r)
	a := reply{status: recorder.Code, header: recorder.Header(), raw: recorder.Body.String()}
	_ = json.Unmarshal(recorder.Body.Bytes(), &a.body)
	return a
}

func key(n int) string { return fmt.Sprintf("key-%030d", n) }

const (
	capacities = "/v1/capacities"
	teamA      = capacities + "/namespace.team-a"
	small      = `{"cpu_millicores":500,"memory_mib":512,"pods":5}`
	createA    = `{"kind":"namespace","name":"team-a","parameters":` + small + `}`
	bigger     = `{"parameters":{"cpu_millicores":1000,"memory_mib":1024,"pods":5}}`
)

func (w *world) get(agent, path string) reply {
	return send(w.server, requestOf(agent, http.MethodGet, path, "", ""))
}

func (w *world) create(agent string, k int) reply {
	return send(w.server, requestOf(agent, http.MethodPost, capacities, createA, key(k)))
}

func (w *world) change(agent string, k int) reply {
	return send(w.server, requestOf(agent, http.MethodPut, teamA, bigger, key(k)))
}

func (w *world) release(agent string, k int) reply {
	return send(w.server, requestOf(agent, http.MethodPost, teamA+"/release", "", key(k)))
}

// want fails unless the reply is this status and code.
func (w *world) want(a reply, status int, code string) {
	w.t.Helper()
	if a.status != status || a.code() != code {
		w.t.Fatalf("got %d %q, want %d %q: %s", a.status, a.code(), status, code, a.raw)
	}
}

func (w *world) wantPhase(phase string) {
	w.t.Helper()
	if got := w.get("alice", teamA); got.phase() != phase {
		w.t.Fatalf("phase %q, want %q: %s", got.phase(), phase, got.raw)
	}
}

// ready makes team-a a ready Capacity of alice, by merge request 1.
func (w *world) ready() {
	w.t.Helper()
	w.want(w.create("alice", 1), 202, "")
	w.gitlab.merge(1)
	w.kube.provision("alice", "500m", "512Mi", "5")
	w.wantPhase("ready observed")
}

func (w *world) writes() int {
	w.gitlab.mu.Lock()
	defer w.gitlab.mu.Unlock()
	return len(w.gitlab.writes)
}

// wantWrites fails unless the server wrote to GitLab this many times since the start.
func (w *world) wantWrites(n int) {
	w.t.Helper()
	if got := w.writes(); got != n {
		w.t.Fatalf("%d writes to GitLab, want %d", got, n)
	}
}
