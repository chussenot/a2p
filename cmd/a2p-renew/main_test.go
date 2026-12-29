package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// world is a GitLab and a Kubernetes that know the two tokens.
type world struct {
	sync.Mutex // an answer that does not arrive orders nothing between the server and the test
	t          *testing.T
	now        time.Time
	secrets    map[string]map[string]any
	valid      map[string]string // token: its number
	calls      []string
	// fails is asked before each call, with what calls has for it: a status, or 0 for none. lost is a call that is
	// done, and whose answer does not arrive.
	fails func(call string) int
	lost  string
}

func newWorld(t *testing.T) (*world, *renewal) {
	w := &world{t: t, now: time.Date(2027, 1, 10, 3, 0, 0, 0, time.UTC), secrets: map[string]map[string]any{},
		valid: map[string]string{"glpat-server-1": "1", "glpat-renewer-2": "2"}, fails: func(string) int { return 0 }}
	w.secret("a2p-gitlab", "glpat-server-1", "2027-01-20", "31", "1")
	w.secret("a2p-renewer", "glpat-renewer-2", "2027-01-20", "32", "2")
	gitlab, kube := httptest.NewServer(http.HandlerFunc(w.gitlab)), httptest.NewServer(http.HandlerFunc(w.kube))
	t.Cleanup(gitlab.Close)
	t.Cleanup(kube.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("job\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return w, &renewal{gitlab: gitlab.URL, project: 7, kubernetes: kube.URL, tokenFile: token, http: http.DefaultClient,
		now: func() time.Time { return w.now }, pause: time.Millisecond, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func (w *world) secret(name, token, expires, user, id string) {
	w.secrets[name] = map[string]any{
		"metadata": map[string]any{"name": name, "resourceVersion": "5", "labels": map[string]any{"of": "the platform"}}, "type": "Opaque",
		"data": map[string]any{"token": []byte(token), "expires": []byte(expires), "user": []byte(user), "id": []byte(id)},
	}
}

// answer says whether the caller goes on, and does not when the call fails.
func (w *world) answer(rw http.ResponseWriter, call string) bool {
	w.calls = append(w.calls, call)
	if status := w.fails(call); status != 0 {
		rw.WriteHeader(status)
		return false
	}
	return true
}

func (w *world) gitlab(rw http.ResponseWriter, r *http.Request) {
	w.Lock()
	defer w.Unlock()
	call := r.Method + " " + r.URL.Path
	if !w.answer(rw, call) {
		return
	}
	by := r.Header.Get("PRIVATE-TOKEN")
	parts := strings.Split(r.URL.Path, "/") // /api/v4/projects/7/service_accounts/31/personal_access_tokens/1/rotate
	var body struct {
		ExpiresAt string `json:"expires_at"`
	}
	if w.valid[by] != "2" && w.valid[by] != "12" || len(parts) != 10 || parts[4] != "7" || json.UnmarshalRead(r.Body, &body) != nil {
		rw.WriteHeader(http.StatusUnauthorized)
		return
	}
	id, former := parts[8], ""
	for token, number := range w.valid {
		if number == id {
			former = token
		}
	}
	if former == "" {
		rw.WriteHeader(http.StatusNotFound)
		return
	}
	delete(w.valid, former)
	w.valid["glpat-new-1"+id] = "1" + id
	if w.lost == call {
		panic(http.ErrAbortHandler)
	}
	_ = json.MarshalWrite(rw, map[string]any{"id": map[string]int{"1": 11, "2": 12}[id], "token": "glpat-new-1" + id, "expires_at": body.ExpiresAt})
}

func (w *world) kube(rw http.ResponseWriter, r *http.Request) {
	w.Lock()
	defer w.Unlock()
	call := r.Method + " " + r.URL.RequestURI()
	if !w.answer(rw, call) {
		return
	}
	name, found := strings.CutPrefix(r.URL.Path, "/api/v1/namespaces/a2p/secrets/")
	if !found || w.secrets[name] == nil || r.Header.Get("Authorization") != "Bearer job" {
		rw.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPut {
		var next map[string]any
		if json.UnmarshalRead(r.Body, &next) != nil || next["metadata"].(map[string]any)["resourceVersion"] == nil {
			rw.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		if r.URL.RawQuery == "" {
			w.secrets[name] = next
		}
		if w.lost == call {
			panic(http.ErrAbortHandler)
		}
	}
	_ = json.MarshalWrite(rw, w.secrets[name])
}

// has says what a Secret holds: the token, the day and the number.
func (w *world) has(name string) string {
	content, err := json.Marshal(w.secrets[name])
	if err != nil {
		w.t.Fatal(err)
	}
	var s struct {
		Metadata struct{ Labels map[string]string }
		Data     struct{ Token, Expires, User, ID []byte }
	}
	if err := json.Unmarshal(content, &s, json.MatchCaseInsensitiveNames(true)); err != nil {
		w.t.Fatal(err)
	}
	if s.Metadata.Labels["of"] != "the platform" {
		w.t.Errorf("%s lost what it had besides", name)
	}
	return strings.Join([]string{string(s.Data.Token), string(s.Data.Expires), string(s.Data.User), string(s.Data.ID)}, " ")
}

const (
	serverSecret  = "/api/v1/namespaces/a2p/secrets/a2p-gitlab"
	renewerSecret = "/api/v1/namespaces/a2p/secrets/a2p-renewer"
	rotateServer  = "POST /api/v4/projects/7/service_accounts/31/personal_access_tokens/1/rotate"
	rotateRenewer = "POST /api/v4/projects/7/service_accounts/32/personal_access_tokens/2/rotate"
)

func TestRenew(t *testing.T) {
	w, r := newWorld(t)
	if err := r.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.has("a2p-gitlab"); got != "glpat-new-11 2027-02-09 31 11" {
		t.Errorf("a2p's Secret: %s", got)
	}
	if got := w.has("a2p-renewer"); got != "glpat-new-12 2027-02-09 32 12" {
		t.Errorf("the renewal's Secret: %s", got)
	}
	// The right to write is tried before the former token is revoked, and a2p's token goes first: what is left of
	// the renewal's own is then no matter for 20 days.
	want := []string{"GET " + renewerSecret,
		"GET " + serverSecret, "PUT " + serverSecret + "?dryRun=All", rotateServer, "GET " + serverSecret, "PUT " + serverSecret,
		"GET " + renewerSecret, "PUT " + renewerSecret + "?dryRun=All", rotateRenewer, "GET " + renewerSecret, "PUT " + renewerSecret}
	if !slices.Equal(w.calls, want) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(w.calls, "\n"), strings.Join(want, "\n"))
	}

	// The next day there is nothing to do.
	w.calls, w.now = nil, w.now.Add(24*time.Hour)
	if err := r.run(t.Context()); err != nil || slices.ContainsFunc(w.calls, func(c string) bool { return !strings.HasPrefix(c, "GET ") }) {
		t.Errorf("a day later: %v, %v", err, w.calls)
	}
}

func TestNotYet(t *testing.T) {
	w, r := newWorld(t)
	w.secret("a2p-gitlab", "glpat-server-1", "2027-01-21", "31", "1") // more than 10 days
	if err := r.run(t.Context()); err != nil || w.has("a2p-gitlab") != "glpat-server-1 2027-01-21 31 1" || w.has("a2p-renewer") != "glpat-new-12 2027-02-09 32 12" {
		t.Errorf("%v, %s, %s", err, w.has("a2p-gitlab"), w.has("a2p-renewer"))
	}
}

// What stops a renewal before the former token is revoked leaves everything as it was.
func TestNothingRevoked(t *testing.T) {
	for name, fails := range map[string]func(string) int{
		"no right to write": func(c string) int { return map[bool]int{true: 403}[strings.Contains(c, "dryRun")] },
		"no Kubernetes":     func(c string) int { return map[bool]int{true: 503}[strings.Contains(c, "secrets")] },
		"no GitLab":         func(c string) int { return map[bool]int{true: 502}[strings.HasPrefix(c, "POST")] },
	} {
		t.Run(name, func(t *testing.T) {
			w, r := newWorld(t)
			w.fails = fails
			if err := r.run(t.Context()); err == nil {
				t.Error("no error")
			}
			if len(w.valid) != 2 || w.has("a2p-gitlab") != "glpat-server-1 2027-01-20 31 1" {
				t.Errorf("%v, %s", w.valid, w.has("a2p-gitlab"))
			}
		})
	}
}

// The new token is written, however long Kubernetes refuses it, since it is the only one that works.
func TestSecretWrittenLate(t *testing.T) {
	w, r := newWorld(t)
	refused := 0
	w.fails = func(call string) int {
		if call == "PUT "+serverSecret && refused < 5 {
			refused++
			return []int{409, 500, 503, 409, 429}[refused-1]
		}
		return 0
	}
	if err := r.run(t.Context()); err != nil || w.has("a2p-gitlab") != "glpat-new-11 2027-02-09 31 11" {
		t.Errorf("%v, %s", err, w.has("a2p-gitlab"))
	}
	if n := len(slices.DeleteFunc(w.calls, func(c string) bool { return c != rotateServer })); n != 1 {
		t.Errorf("rotated %d times", n)
	}
}

// Somebody who does not wait makes a token by hand, which revokes the one that the job still has to write.
func TestSecretOfSomebodyElse(t *testing.T) {
	w, r := newWorld(t)
	w.fails = func(call string) int {
		if call != "PUT "+serverSecret {
			return 0
		}
		w.secret("a2p-gitlab", "glpat-by-hand", "2027-02-09", "31", "40")
		return 503
	}
	if err := r.run(t.Context()); err == nil || !strings.Contains(err.Error(), "another token") || w.has("a2p-gitlab") != "glpat-by-hand 2027-02-09 31 40" {
		t.Errorf("%v, %s", err, w.has("a2p-gitlab"))
	}
	if slices.Contains(w.calls, rotateRenewer) {
		t.Error("the renewal's own token was rotated after a failure")
	}
}

// The answer to the write is lost: the next look finds the token.
func TestSecretWrittenWithoutAnAnswer(t *testing.T) {
	w, r := newWorld(t)
	w.lost = "PUT " + serverSecret
	if err := r.run(t.Context()); err != nil || w.has("a2p-gitlab") != "glpat-new-11 2027-02-09 31 11" {
		t.Errorf("%v, %s", err, w.has("a2p-gitlab"))
	}
	if n := len(slices.DeleteFunc(w.calls, func(c string) bool { return c != "PUT "+serverSecret })); n != 1 {
		t.Errorf("written %d times", n)
	}
}

// A rotation whose answer is lost is not repeated: GitLab would refuse the token that is known. The renewal's own is
// then left alone, as the next person who looks needs one that works.
func TestAnswerLost(t *testing.T) {
	w, r := newWorld(t)
	w.lost = rotateServer
	err := r.run(t.Context())
	w.Lock()
	defer w.Unlock()
	if err == nil || !strings.Contains(err.Error(), "a2p-gitlab") {
		t.Errorf("%v", err)
	}
	if n := len(slices.DeleteFunc(slices.Clone(w.calls), func(c string) bool { return c != rotateServer })); n != 1 {
		t.Errorf("rotated %d times", n)
	}
	if slices.Contains(w.calls, rotateRenewer) {
		t.Error("the renewal's own token was rotated after a failure")
	}
}

func TestSaysNoToken(t *testing.T) {
	w, r := newWorld(t)
	var logs bytes.Buffer
	r.log = slog.New(slog.NewJSONHandler(&logs, nil))
	if err := r.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.fails = func(string) int { return 500 }
	if err := r.run(t.Context()); err == nil || strings.Contains(err.Error()+logs.String(), "glpat-") || !strings.Contains(logs.String(), "2027-02-09") {
		t.Errorf("%v\n%s", err, logs.String())
	}
}

func TestSecretThatIsNotReadable(t *testing.T) {
	for name, change := range map[string]func(w *world){
		"no day":    func(w *world) { w.secret("a2p-gitlab", "glpat-server-1", "soon", "31", "1") },
		"no token":  func(w *world) { w.secret("a2p-gitlab", "", "2027-01-20", "31", "1") },
		"no number": func(w *world) { w.secret("a2p-gitlab", "glpat-server-1", "2027-01-20", "31", "1/../2") },
		"no user":   func(w *world) { w.secret("a2p-gitlab", "glpat-server-1", "2027-01-20", "", "1") },
	} {
		t.Run(name, func(t *testing.T) {
			w, r := newWorld(t)
			change(w)
			if err := r.run(t.Context()); err == nil || !strings.Contains(err.Error(), "a2p-gitlab") || slices.Contains(w.calls, rotateServer) {
				t.Errorf("%v, %v", err, w.calls)
			}
		})
	}
}

// The file is the server's own, in which scripts/gitlab.sh fills in the project.
func TestProjectOf(t *testing.T) {
	config, err := os.ReadFile("../../platform/a2p-server/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := projectOf(config); err == nil {
		t.Error("a configuration in which nobody filled in the project was accepted")
	}
	filled := bytes.Replace(config, []byte(`"project_id": 0`), []byte(`"project_id": 7`), 1)
	address, number, err := projectOf(filled)
	if err != nil || address != "http://gitlab.gitlab.svc" || number != 7 {
		t.Errorf("got %q %d %v", address, number, err)
	}
}
