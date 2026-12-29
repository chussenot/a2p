package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

// project returns a Project whose GitLab answers with handler.
func project(t *testing.T, handler http.HandlerFunc) *Project {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return New(server.URL, 7, "a2p-server", token)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The promise of ADR-0007, checked in the source: two calls write, and no code outside the
// package upstream builds a request to a system.
func TestOnlyWrites(t *testing.T) {
	posts, others := []string{}, regexp.MustCompile(`http\.Method(Put|Patch|Delete)|"(PUT|PATCH|DELETE)"`)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dir := filepath.Base(filepath.Dir(path))
		for range regexp.MustCompile(`client\.Post\(`).FindAll(source, -1) {
			posts = append(posts, dir)
		}
		if (dir == "upstream" || dir == "gitlab" || dir == "kube") && others.Match(source) {
			t.Errorf("%s has a method that changes or deletes", path)
		}
		// ucp fetches profiles, with GET only.
		if n := len(regexp.MustCompile(`http\.(NewRequest|Post|PostForm|Get|Head)\w*\(`).FindAll(source, -1)); n > 0 && dir != "upstream" && dir != "ucp" {
			t.Errorf("%s builds a request of its own", path)
		}
		if strings.Contains(string(source), "os/exec") {
			t.Errorf("%s runs a program", path)
		}
		return nil
	})
	if err != nil || !slices.Equal(posts, []string{"gitlab", "gitlab"}) {
		t.Errorf("the writes are in %v, want two in gitlab (%v)", posts, err)
	}
}

// GitLab can say for a moment that a branch it just made does not exist.
func TestMergeRequestOfANewBranch(t *testing.T) {
	calls, refusals, status := 0, 1, http.StatusBadRequest
	p := project(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls <= refusals {
			w.WriteHeader(status)
			return
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"iid":3}`)
	})
	if m, err := p.CreateMergeRequest(context.Background(), "b", "t", "d"); err != nil || m.Number != 3 || calls != 2 {
		t.Errorf("%v, %v after %d calls", m.Number, err, calls)
	}
	calls, refusals = 0, 99
	synctest.Test(t, func(t *testing.T) { // the pauses take no real time
		p := New("http://gitlab", 7, "a2p-server", p.client.TokenFile)
		p.client.HTTP = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
		})}
		start := time.Now()
		_, err := p.CreateMergeRequest(t.Context(), "b", "t", "d")
		if took := time.Since(start); !errors.Is(err, upstream.ErrInvalid) || calls != 5 || took != 7500*time.Millisecond {
			t.Errorf("%v after %d calls and %s", err, calls, took)
		}
	})
	calls = 0
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if _, err := p.CreateMergeRequest(ctx, "b", "t", "d"); !errors.Is(err, upstream.ErrInvalid) || calls != 2 {
		t.Errorf("%v after %d calls", err, calls)
	}
	// What may have been carried out is never repeated.
	for _, status = range []int{http.StatusInternalServerError, http.StatusConflict, http.StatusForbidden} {
		calls = 0
		if _, err := p.CreateMergeRequest(context.Background(), "b", "t", "d"); err == nil || calls != 1 {
			t.Errorf("%d: %v after %d calls", status, err, calls)
		}
	}
}

func TestReads(t *testing.T) {
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "secret" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/7/repository/files/dir%2Fa.json/raw":
			fmt.Fprintf(w, "{%s}", strings.TrimPrefix(q.Get("ref"), "main"))
		case "/api/v4/projects/7/repository/commits":
			switch {
			case q.Get("ref_name") != "main" || q.Get("path") != "dir/a.json":
				fmt.Fprint(w, `[]`)
			case q.Get("page") == "2":
				fmt.Fprint(w, `[{"id":"old","message":"wanted"},{"id":"older","message":"wanted"}]`)
			default:
				w.Header().Set("X-Next-Page", "2")
				fmt.Fprint(w, `[{"id":"abc","message":"other","committed_date":"2026-12-24T11:00:00.000+01:00"}]`)
			}
		case "/api/v4/projects/7/repository/tree":
			switch {
			case q.Get("ref") != "main" || q.Get("path") != "dir":
				w.WriteHeader(http.StatusNotFound)
			case q.Get("recursive") == "true":
				fmt.Fprint(w, `[{"name":"sub","path":"dir/sub","type":"tree"},{"name":"a.json","path":"dir/a.json","type":"blob"},{"name":"c.json","path":"dir/sub/c.json","type":"blob"}]`)
			case q.Get("page") == "2":
				fmt.Fprint(w, `[{"name":"b.json","type":"blob"}]`)
			default:
				w.Header().Set("X-Next-Page", "2")
				fmt.Fprint(w, `[{"name":"sub","type":"tree"},{"name":"a.json","type":"blob"}]`)
			}
		case "/api/v4/projects/7/merge_requests/4/commits":
			fmt.Fprint(w, `[{"id":"c1","message":"hello"}]`)
		case "/api/v4/projects/7/repository/commits/pushed/merge_requests":
			fmt.Fprint(w, `[]`)
		case "/api/v4/projects/7/repository/commits/ours/merge_requests":
			fmt.Fprint(w, `[{"iid":1,"state":"merged","target_branch":"main","author":{"username":"mallory"}},{"iid":2,"state":"locked","target_branch":"main","author":{"username":"a2p-server"}},
				{"iid":3,"state":"opened","target_branch":"main","author":{"username":"mallory"}}]`)
		case "/api/v4/projects/7/repository/commits/theirs/merge_requests":
			fmt.Fprint(w, `[{"iid":1,"state":"merged","target_branch":"main","author":{"username":"mallory"}}]`)
		case "/api/v4/projects/7/repository/commits/elsewhere/merge_requests":
			fmt.Fprint(w, `[{"iid":1,"state":"merged","target_branch":"other","author":{"username":"a2p-server"}}]`)
		case "/api/v4/projects/7/repository/compare":
			if q.Get("from") != "main" || q.Get("to") != "a2p/namespace/x/1" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"commits":[{"id":"c1","message":"hello"}],"diffs":[{"old_path":"a","new_path":"b","new_file":false,"deleted_file":true}]}`)
		case "/api/v4/projects/7/repository/merge_base":
			switch q["refs[]"][0] {
			case "new":
				fmt.Fprintf(w, `{"id":%q}`, q["refs[]"][1])
			case "old":
				fmt.Fprint(w, `{"id":"older"}`)
			case "foreign":
				w.WriteHeader(http.StatusNotFound)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/api/v4/projects/7/pipelines":
			fmt.Fprint(w, `[{"id":2,"sha":"b"},{"id":1,"sha":"a"}]`)
		case "/api/v4/projects/7/pipelines/2/jobs":
			fmt.Fprint(w, `[{"name":"other","status":"failed"},{"name":"apply","status":"success"}]`)
		case "/api/v4/projects/7/merge_requests":
			if q.Has("updated_after") {
				if want := "author_username=a2p-server&order_by=updated_at&page=2&per_page=100&scope=all&sort=asc&state=all&updated_after=2026-12-24T10%3A00%3A00.005Z"; q.Encode() != want {
					t.Errorf("query %s, want %s", q.Encode(), want)
				}
				fmt.Fprint(w, `[{"iid":3,"target_branch":"main","author":{"username":"mallory"}},{"iid":2,"target_branch":"other","author":{"username":"a2p-server"}},
					{"iid":1,"target_branch":"main","author":{"username":"a2p-server"},"updated_at":"2026-12-24T10:00:00.005Z","closed_by":{"username":"owner"}}]`)
				return
			}
			if q.Get("order_by") == "created_at" {
				if want := "author_username=a2p-server&order_by=created_at&page=" + q.Get("page") + "&per_page=100&scope=all&sort=asc&state=all"; q.Encode() != want {
					t.Errorf("query %s, want %s", q.Encode(), want)
				}
				if q.Get("page") == "2" {
					fmt.Fprint(w, `[{"iid":2}]`)
					return
				}
				w.Header().Set("X-Next-Page", "2")
				fmt.Fprint(w, `[{"iid":1}]`)
				return
			}
			if q.Get("author_username") != "a2p-server" || q.Get("source_branch") != "b" || q.Get("target_branch") != "main" ||
				q.Get("state") != "all" || q.Get("scope") != "all" || q.Has("search") {
				t.Errorf("query %v", q)
			}
			fmt.Fprint(w, `[{"iid":4,"source_branch":"b","target_branch":"main","author":{"username":"a2p-server"},"merged_at":null,
					"updated_at":"2026-12-24T10:00:00Z","merge_user":{"username":"owner"},"closed_by":null},
				{"iid":3,"source_branch":"c","target_branch":"main","author":{"username":"a2p-server"}},
				{"iid":2,"source_branch":"b","target_branch":"main","author":{"username":"mallory"}},
				{"iid":1,"source_branch":"b","target_branch":"other","author":{"username":"a2p-server"}}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	if b, ok, err := p.File(ctx, "dir/a.json"); err != nil || !ok || string(b) != "{}" {
		t.Errorf("File: %s, %v, %v", b, ok, err)
	}
	if _, ok, err := p.File(ctx, "dir/none.json"); err != nil || ok {
		t.Errorf("File that does not exist: %v, %v", ok, err)
	}
	if cs, err := p.FileCommits(ctx, "dir/a.json"); err != nil || len(cs) != 3 || cs[0].ID != "abc" || cs[1].ID != "old" || cs[1].Message != "wanted" || cs[2].ID != "older" ||
		!cs[0].CommittedAt.Equal(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("FileCommits: %v, %v", cs, err)
	}
	if cs, err := p.FileCommits(ctx, "dir/none.json"); err != nil || len(cs) != 0 {
		t.Errorf("FileCommits of nothing: %v, %v", cs, err)
	}
	if names, err := p.Files(ctx, "dir"); err != nil || !slices.Equal(names, []string{"a.json", "b.json"}) {
		t.Errorf("Files: %v, %v", names, err)
	}
	if names, err := p.Files(ctx, "none"); err != nil || len(names) != 0 {
		t.Errorf("Files of nothing: %v, %v", names, err)
	}
	if paths, err := p.Tree(ctx, "dir"); err != nil || !slices.Equal(paths, []string{"dir/a.json", "dir/sub/c.json"}) {
		t.Errorf("Tree: %v, %v", paths, err)
	}
	if paths, err := p.Tree(ctx, "none"); err != nil || len(paths) != 0 {
		t.Errorf("Tree of nothing: %v, %v", paths, err)
	}
	if ms, err := p.MergeRequests(ctx); err != nil || len(ms) != 2 || ms[0].Number != 1 || ms[1].Number != 2 {
		t.Errorf("MergeRequests: %v, %v", ms, err)
	}
	if cs, err := p.CommitsOf(ctx, 4); err != nil || len(cs) != 1 || cs[0].ID != "c1" || cs[0].Message != "hello" {
		t.Errorf("CommitsOf: %v, %v", cs, err)
	}
	for commit, want := range map[string]string{"pushed": "", "ours": "false true ", "theirs": "false ", "elsewhere": ""} {
		ms, err := p.CameWith(ctx, commit)
		got := ""
		for i := range ms {
			got += fmt.Sprint(p.Own(&ms[i]), " ")
		}
		if err != nil || got != want {
			t.Errorf("CameWith(%s): own %q, %v", commit, got, err)
		}
	}
	if sha, err := p.LastCommit(ctx, "dir/a.json"); err != nil || sha != "abc" {
		t.Errorf("LastCommit: %q, %v", sha, err)
	}
	if sha, err := p.LastCommit(ctx, "dir/none.json"); err != nil || sha != "" {
		t.Errorf("LastCommit of nothing: %q, %v", sha, err)
	}
	for commit, want := range map[string]bool{"new": true, "old": false, "x": true, "foreign": false} {
		if got, err := p.Contains(ctx, commit, "x"); err != nil || got != want {
			t.Errorf("Contains(%s): %v, %v", commit, got, err)
		}
	}
	if _, err := p.Contains(ctx, "unknown", "x"); !errors.Is(err, ErrUnknownCommit) {
		t.Errorf("Contains of an unknown commit: %v", err)
	}
	if b, ok, err := p.FileOf(ctx, "x", "dir/a.json"); err != nil || !ok || string(b) != "{x}" {
		t.Errorf("FileOf: %s, %v, %v", b, ok, err)
	}
	if d, ok, err := p.Difference(ctx, "a2p/namespace/x/1"); err != nil || !ok || len(d.Commits) != 1 || d.Commits[0].ID != "c1" || d.Commits[0].Message != "hello" ||
		len(d.Files) != 1 || d.Files[0].OldPath != "a" || d.Files[0].NewPath != "b" || d.Files[0].New || !d.Files[0].Deleted {
		t.Errorf("Difference: %v, %v, %v", d, ok, err)
	}
	if _, ok, err := p.Difference(ctx, "none"); err != nil || ok {
		t.Errorf("Difference of no branch: %v, %v", ok, err)
	}
	if ps, err := p.Pipelines(ctx); err != nil || len(ps) != 2 || ps[0].SHA != "b" {
		t.Errorf("Pipelines: %v, %v", ps, err)
	}
	if j, err := p.Job(ctx, Pipeline{ID: 2}, "apply"); err != nil || j.Status != "success" {
		t.Errorf("Job: %v, %v", j, err)
	}
	if ms, err := p.MergeRequestsOf(ctx, "b"); err != nil || len(ms) != 1 || ms[0].Number != 4 || ms[0].UpdatedAt.IsZero() || ms[0].MergeUser.Username != "owner" {
		t.Errorf("MergeRequestsOf: %v, %v", ms, err)
	}
	since := time.Date(2026, 12, 24, 11, 0, 0, 5e6, time.FixedZone("", 3600))
	if ms, err := p.UpdatedMergeRequests(ctx, since, 2); err != nil || len(ms) != 3 || p.Own(&ms[0]) || p.Own(&ms[1]) || !p.Own(&ms[2]) || !ms[2].UpdatedAt.Equal(since) || ms[2].ClosedBy.Username != "owner" {
		t.Errorf("UpdatedMergeRequests: %v, %v", ms, err)
	}
}

func TestWrites(t *testing.T) {
	var bodies []map[string]any
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		content, _ := io.ReadAll(r.Body)
		if json.Unmarshal(content, &body) != nil || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, content)
		}
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusCreated)
		if strings.HasSuffix(r.URL.Path, "/commits") {
			fmt.Fprint(w, `{"id":"c1"}`)
			return
		}
		fmt.Fprint(w, `{"iid":4,"web_url":"http://gitlab/x"}`)
	})
	ctx := context.Background()
	if sha, err := p.CreateCommit(ctx, Commit{Branch: "b", Message: "m", AuthorName: "a", AuthorEmail: "e", Action: "delete", Path: "f"}); err != nil || sha != "c1" {
		t.Fatalf("%q, %v", sha, err)
	}
	m, err := p.CreateMergeRequest(ctx, "b", "t", "d")
	if err != nil || m.Number != 4 {
		t.Fatalf("%v, %v", m, err)
	}
	if bodies[0]["branch"] != "b" || bodies[0]["start_branch"] != "main" || bodies[1]["target_branch"] != "main" || bodies[1]["remove_source_branch"] != true {
		t.Errorf("bodies: %v", bodies)
	}
	if action := bodies[0]["actions"].([]any)[0].(map[string]any); action["action"] != "delete" || action["file_path"] != "f" || action["content"] != nil {
		t.Errorf("action: %v", action)
	}
}

func TestPushOf(t *testing.T) {
	calls := map[string]int{}
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		calls[r.URL.Path]++
		switch r.URL.Path {
		case "/api/v4/projects/7/repository/commits/x":
			fmt.Fprint(w, `{"id":"x","committed_date":"2026-12-24T11:00:00.000+01:00"}`)
		case "/api/v4/projects/7/repository/commits/not-pushed":
			fmt.Fprint(w, `{"id":"not-pushed","committed_date":"2026-12-25T11:00:00.000+01:00"}`)
		case "/api/v4/projects/7/pipelines":
			if want := "order_by=id&page=" + q.Get("page") + "&per_page=100&ref=main&sort=asc&source=push&updated_after=2026-12-2"; !strings.HasPrefix(q.Encode(), want) {
				t.Errorf("query %s, want %s", q.Encode(), want)
			}
			switch {
			case !strings.HasSuffix(q.Get("updated_after"), "T10:00:00Z"):
				t.Errorf("updated_after %s", q.Get("updated_after"))
			case strings.HasPrefix(q.Get("updated_after"), "2026-12-25"):
				fmt.Fprint(w, `[{"id":1,"sha":"before"}]`)
			case q.Get("page") == "1":
				w.Header().Set("X-Next-Page", "2")
				fmt.Fprint(w, `[{"id":1,"sha":"before"},{"id":2,"sha":"lost"}]`)
			case q.Get("page") == "2":
				w.Header().Set("X-Next-Page", "3")
				fmt.Fprint(w, `[{"id":5,"sha":"with","source":"push"},{"id":6,"sha":"later"}]`)
			default:
				t.Errorf("page %s was read", q.Get("page"))
			}
		case "/api/v4/projects/7/repository/merge_base":
			switch q["refs[]"][0] {
			case "before":
				fmt.Fprint(w, `{"id":"older"}`)
			case "with", "later":
				fmt.Fprintf(w, `{"id":%q}`, q["refs[]"][1])
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for range 2 {
		if push, found, err := p.PushOf(t.Context(), "x"); err != nil || !found || push.ID != 5 || push.Source != "push" {
			t.Errorf("the push of x: %+v, %v, %v", push, found, err)
		}
	}
	if n := calls["/api/v4/projects/7/repository/commits/x"]; n != 1 {
		t.Errorf("the date of the commit was asked %d times", n)
	}
	for _, commit := range []string{"not-pushed", "unknown"} {
		if push, found, err := p.PushOf(t.Context(), commit); err != nil || found || push.ID != 0 {
			t.Errorf("the push of %s: %+v, %v, %v", commit, push, found, err)
		}
	}
}

func TestArtifact(t *testing.T) {
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/7/jobs/3/artifacts/evidence/x.json":
			fmt.Fprint(w, "text")
		case "/api/v4/projects/7/jobs/4/artifacts/evidence/x.json":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	if b, found, err := p.Artifact(t.Context(), Job{ID: 3}, "evidence/x.json"); err != nil || !found || string(b) != "text" {
		t.Errorf("Artifact: %s, %v, %v", b, found, err)
	}
	if _, found, err := p.Artifact(t.Context(), Job{ID: 3}, "evidence/y.json"); err != nil || found {
		t.Errorf("an artifact that is not there: %v, %v", found, err)
	}
	if _, found, err := p.Artifact(t.Context(), Job{ID: 4}, "evidence/x.json"); !errors.Is(err, upstream.ErrRefused) || found {
		t.Errorf("an artifact that the token may not read: %v, %v", found, err)
	}
}

func TestFailures(t *testing.T) {
	for status, want := range map[int]error{
		400: upstream.ErrInvalid, 401: upstream.ErrRefused, 403: upstream.ErrRefused, 302: upstream.ErrRefused,
		409: upstream.ErrConflict, 429: upstream.ErrUnavailable, 500: upstream.ErrUnavailable, 502: upstream.ErrUnavailable,
	} {
		p := project(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1/")
			w.WriteHeader(status)
			fmt.Fprint(w, "the body has secret things")
		})
		_, err := p.MergeRequestsOf(context.Background(), "hidden")
		if !errors.Is(err, want) {
			t.Errorf("%d: %v, want %v", status, err, want)
		}
		for _, secret := range []string{"secret", "hidden"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%d: the error shows %q: %v", status, secret, err)
			}
		}
	}
	if err := New("http://127.0.0.1:1", 7, "x", os.DevNull).Ping(context.Background()); !errors.Is(err, upstream.ErrUnavailable) {
		t.Errorf("nobody listens: %v", err)
	}
	p := project(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "not JSON") })
	if err := p.Ping(context.Background()); !errors.Is(err, upstream.ErrUnavailable) {
		t.Errorf("not JSON: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.CreateCommit(ctx, Commit{}); !errors.Is(err, upstream.ErrUnavailable) {
		t.Errorf("a cut off write: %v", err)
	}
}

func TestTokenRotation(t *testing.T) {
	var got string
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("PRIVATE-TOKEN")
		fmt.Fprint(w, `{}`)
	})
	if err := p.Ping(context.Background()); err != nil || got != "secret" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := os.WriteFile(p.client.TokenFile, []byte("rotated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.Ping(context.Background()); err != nil || got != "rotated" {
		t.Errorf("%q, %v", got, err)
	}
	if err := os.Remove(p.client.TokenFile); err != nil {
		t.Fatal(err)
	}
	if err := p.Ping(context.Background()); !errors.Is(err, upstream.ErrRefused) {
		t.Errorf("without a token: %v", err)
	}
}

// What cannot change is asked once, and a full memory starts again.
func TestMemory(t *testing.T) {
	calls, status := 0, "failed"
	p := project(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasSuffix(r.URL.Path, "/merge_base") {
			fmt.Fprint(w, `{"id":"x"}`)
			return
		}
		fmt.Fprintf(w, `[{"name":"apply","status":%q,"started_at":"2026-12-24T10:00:00.123Z","finished_at":null}]`, status)
	})
	job := func(want int, wanted string, of Pipeline, name string) {
		t.Helper()
		calls = 0
		if got, err := p.Job(t.Context(), of, name); err != nil || got.Status != wanted || wanted != "" && got.Started.IsZero() || calls != want {
			t.Errorf("%s of %v: %v after %d calls, %v", name, of, got, calls, err)
		}
	}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	finished := Pipeline{ID: 1, Status: "failed", UpdatedAt: at}
	job(1, "failed", finished, "apply")
	job(0, "failed", finished, "apply")
	job(1, "", finished, "other")
	job(0, "", finished, "other")
	job(1, "failed", Pipeline{ID: 2, Status: "failed", UpdatedAt: at}, "apply")
	status = "running" // again, and the list is from before
	job(1, "running", Pipeline{ID: 3, Status: "failed", UpdatedAt: at}, "apply")
	job(1, "running", Pipeline{ID: 3, Status: "failed", UpdatedAt: at}, "apply")
	status = "success"
	job(1, "success", Pipeline{ID: 1, Status: "running", UpdatedAt: at.Add(time.Second)}, "apply")
	job(1, "success", Pipeline{ID: 1, Status: "running", UpdatedAt: at.Add(time.Second)}, "apply")
	job(1, "success", Pipeline{ID: 1, Status: "success", UpdatedAt: at.Add(time.Minute)}, "apply")
	job(1, "success", Pipeline{ID: 1, Status: "success"}, "apply")
	job(1, "success", Pipeline{ID: 1, Status: "success"}, "apply") // without its time nothing is sure

	calls = 0
	for _, commit := range []string{"a", "a", "b", "b"} {
		if yes, err := p.Contains(t.Context(), commit, "x"); err != nil || !yes {
			t.Errorf("Contains(%s): %v, %v", commit, yes, err)
		}
	}
	if calls != 2 {
		t.Errorf("%d calls", calls)
	}
	for i := range 3 * remembered {
		p.contains.put([2]string{fmt.Sprint(i), "x"}, true)
	}
	if n := len(p.contains.known); n > remembered {
		t.Errorf("%d answers are kept", n)
	}
}
