package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

const (
	owner   = "agt-0123456789abcdef0123456789abcdef"
	other   = "agt-ffffffffffffffffffffffffffffffff"
	zeros   = "0000000000000000000000000000000000000000"
	sources = "../../terraform/modules"
	quota   = "a2p-ns-team-a/resourcequotas/capacity"
)

// uid is the id of the n-th Capacity of a test.
func uid(n int) string { return fmt.Sprintf("cap-%032x", n) }

func file(name string) string { return "capacity/terraform/local/namespace/" + name + ".json" }

// namespace is the file of one.
func namespace(name, uid string, pods, version int) string {
	return fmt.Sprintf(`{"format": 2, "kind": "namespace", "name": %q, "uid": %q, "owner": %q,
 "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": %d}, "settings": {"root_module": %d}}`, name, uid, owner, pods, version)
}

// providers are those of the lock file, unpacked as in the image of the jobs. They are downloaded once.
var providers = sync.OnceValues(func() (string, error) { return unpacked("kubernetes/namespace/1") })

func unpacked(module string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "a2p", "terraform-providers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := os.MkdirTemp(dir, ".data-")
	if err != nil {
		return "", err
	}
	c := exec.Command("terraform", "-chdir="+filepath.Join(sources, module), "init", "-backend=false", "-lockfile=readonly", "-no-color")
	c.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+dir, "TF_DATA_DIR="+data)
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("terraform init: %w: %s", err, out)
	}
	return dir, os.RemoveAll(data)
}

// project is the project of requests, with a cluster behind its jobs.
type project struct {
	*testing.T
	*world
	dir   string
	place string
	clone string // that of the job
	limit string
}

func newProject(t *testing.T) *project {
	t.Parallel()
	return unparallel(t)
}

func unparallel(t *testing.T) *project {
	p := &project{T: t, world: newWorld(t), dir: t.TempDir(), clone: "job", limit: "1h"}
	for _, args := range [][]string{
		{"init", "--quiet", "--bare", "--initial-branch=main", "origin"},
		{"clone", "--quiet", "origin", "author"},
	} {
		p.git("", args...)
	}
	p.git("author", "config", "user.name", "test")
	p.git("author", "config", "user.email", "test@example.com")
	p.commit("README.md", "requests")
	p.git("", "clone", "--quiet", "origin", "job")
	if err := os.CopyFS(filepath.Join(p.dir, "modules"), os.DirFS(sources)); err != nil {
		t.Fatal(err)
	}
	p.place = fmt.Sprintf(`{"provider": "kubernetes", "account": "", "region": "", "terraform": {
 "backend": {"http": {"address": "%[1]s/state/{uid}", "lock_address": "%[1]s/state/{uid}", "unlock_address": "%[1]s/state/{uid}", "retry_max": 0}},
 "provider": {"kubernetes": {"host": "%[1]s"}}}}`, p.URL)
	return p
}

func (p *project) git(dir string, args ...string) string {
	p.Helper()
	c := exec.Command("git", args...)
	c.Dir = filepath.Join(p.dir, dir)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		p.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit puts files on main, each a path and its content, and empty to remove it.
func (p *project) commit(files ...string) string {
	p.Helper()
	p.change(files...)
	p.git("author", "push", "--quiet", "--force", "origin", "HEAD:refs/heads/main")
	return p.git("author", "rev-parse", "HEAD")
}

func (p *project) change(files ...string) {
	p.Helper()
	for i := 0; i < len(files); i += 2 {
		at := filepath.Join(p.dir, "author", files[i])
		if files[i+1] == "" {
			p.git("author", "rm", "--quiet", files[i])
			continue
		}
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			p.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(files[i+1]), 0o600); err != nil {
			p.Fatal(err)
		}
	}
	p.git("author", "add", "--all")
	p.git("author", "commit", "--quiet", "--message=change")
}

// merge plans and merges a branch with these commits as GitLab does, and applies the push.
func (p *project) merge(planned, applied int, commits ...[]string) {
	p.Helper()
	before := p.git("author", "rev-parse", "HEAD")
	p.git("author", "checkout", "--quiet", "-B", "work")
	for _, files := range commits {
		p.change(files...)
	}
	p.git("author", "push", "--quiet", "--force", "origin", "work")
	p.git("job", "fetch", "--quiet", "origin", "work")
	p.must(planned, "plan", "--commit="+p.git("author", "rev-parse", "HEAD"))
	p.git("author", "checkout", "--quiet", "main")
	p.git("author", "merge", "--quiet", "--no-ff", "--no-edit", "work")
	p.git("author", "push", "--quiet", "origin", "HEAD:refs/heads/main")
	p.must(applied, "apply", "--before="+before, "--commit="+p.git("author", "rev-parse", "HEAD"))
}

// job runs the program as a job does, and gives its exit code and its log.
func (p *project) job(command string, args ...string) (int, string) {
	p.Helper()
	dir, err := providers()
	if err != nil {
		p.Fatal(err)
	}
	var log bytes.Buffer
	code := run(p.Context(), append([]string{command, "--placement=local", "--place=" + p.place,
		"--modules=" + filepath.Join(p.dir, "modules"), "--providers=" + dir, "--repository=" + filepath.Join(p.dir, p.clone),
		"--evidence=" + filepath.Join(p.dir, "evidence"), "--job-limit=" + p.limit, "--lock-timeout=1s"}, args...), &log)
	return code, log.String()
}

// must runs a job that has to end with a code, and gives its log.
func (p *project) must(code int, command string, args ...string) string {
	p.Helper()
	got, log := p.job(command, args...)
	if got != code {
		p.Fatalf("%s %v ends with %d and not %d:\n%s", command, args, got, code, log)
	}
	return log
}

// push commits files and runs the job of the push.
func (p *project) push(code int, files ...string) (log string) {
	p.Helper()
	before := p.git("author", "rev-parse", "HEAD")
	return p.must(code, "apply", "--before="+before, "--commit="+p.commit(files...))
}

// says reads a document as a2p does, and compares it: its outcome, "ended" or its resources, and its message.
func (p *project) says(uid, want string) terraform.Document {
	p.Helper()
	content, err := os.ReadFile(filepath.Join(p.dir, "evidence", uid+".json"))
	if err != nil {
		p.Fatal(err)
	}
	d, err := terraform.ReadDocument(content)
	if err != nil {
		p.Fatalf("%v: %s", err, content)
	}
	said := []string{d.Outcome}
	if d.Ended {
		said = append(said, "ended")
	}
	for _, r := range d.Resources {
		said = append(said, strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(r.Type, "kubernetes_"), "_v1")+"="+string(r.State)+" "+r.Health))
	}
	if d.Message != "" {
		said = append(said, d.Message)
	}
	if got := strings.Join(said, ", "); got != want && !strings.HasSuffix(want, "…") || !strings.HasPrefix(got, strings.TrimSuffix(want, "…")) {
		p.Errorf("the document of %s says\n%s\nand not\n%s", uid, got, want)
	}
	return d
}

// version adds a version of the root module that none of the repository has, made from the first one: each pair is a file, an old and a new text.
func (p *project) version(n int, changes ...string) {
	p.Helper()
	dir := filepath.Join(p.dir, "modules/kubernetes/namespace")
	to := filepath.Join(dir, fmt.Sprint(n))
	if err := os.CopyFS(to, os.DirFS(filepath.Join(dir, "1"))); err != nil {
		p.Fatal(err)
	}
	for i := 0; i < len(changes); i += 3 {
		text, err := os.ReadFile(filepath.Join(to, changes[i]))
		if err != nil {
			p.Fatal(err)
		}
		if !strings.Contains(string(text), changes[i+1]) {
			p.Fatalf("%s has no %q", changes[i], changes[i+1])
		}
		if err := os.WriteFile(filepath.Join(to, changes[i]), []byte(strings.Replace(string(text), changes[i+1], changes[i+2], 1)), 0o600); err != nil {
			p.Fatal(err)
		}
	}
}

// holds makes the lock of a state that of a job which took it so long ago, and gives the one that was there.
func (p *project) holds(uid string, ago time.Duration) (former []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	former = p.locks[uid]
	p.locks[uid] = fmt.Appendf(nil, `{"ID": "11111111-1111-1111-1111-111111111111", "Operation": "OperationTypeApply", "Who": "job@one", "Version": "1.17.3", "Created": %q, "Path": ""}`,
		time.Now().Add(-ago).UTC().Format(time.RFC3339Nano))
	return former
}

func (p *project) free(uid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.locks, uid)
}

func (p *project) pods(want string) {
	p.Helper()
	q := p.get(quota)
	if q == nil {
		p.Fatal("there is no quota")
	}
	if got := q["spec"].(object)["hard"].(object)["pods"]; got != want {
		p.Errorf("the namespace has %v pods and not %s", got, want)
	}
}

const (
	whole = "succeeded, limit_range=matching working, namespace=matching working, resource_quota=matching working"
	ended = "succeeded, ended"
)

func TestLife(t *testing.T) {
	p := newProject(t)
	team, a := file("team-a"), uid(1)
	p.push(0, team, namespace("team-a", a, 5, 1))
	d := p.says(a, whole)
	if d.Capacity != "namespace.team-a" || d.Placement != "local" || d.Action != "apply" || d.Revision != p.git("author", "rev-parse", "HEAD") {
		t.Errorf("the document is %+v", d)
	}
	p.pods("5")
	if got := p.get("a2p-ns-team-a")["metadata"].(object)["annotations"]; fmt.Sprint(got) != fmt.Sprint(object{"a2p.chussenot.github.io/owner": owner, "a2p.chussenot.github.io/uid": a}) {
		t.Errorf("the namespace says %v", got)
	}
	// Whatever a state holds, a job that plans can read it.
	for _, word := range []string{"password", "token", "secret", "private_key"} {
		if bytes.Contains(bytes.ToLower(p.states[a]), []byte(word)) {
			t.Errorf("the state has something called %s", word)
		}
	}

	p.push(0, team, namespace("team-a", a, 10, 1))
	p.pods("10")
	writes := p.wrote("")
	p.must(0, "refresh")
	if p.says(a, whole); p.wrote("") != writes {
		t.Error("a look has written")
	}
	p.must(0, "finish") // nothing was released
	p.pods("10")

	p.lag = 2
	log := p.push(0, team, "")
	p.says(a, ended)
	if p.get("a2p-ns-team-a") != nil {
		t.Errorf("the namespace is still there:\n%s", log)
	}
	p.must(0, "finish")
	p.says(a, ended)
	p.must(0, "apply", "--before="+zeros, "--commit="+zeros)

	// Whoever puts the file back finds a Capacity that has ended.
	p.push(1, team, namespace("team-a", a, 10, 1))
	p.says(a, "failed, namespace.team-a has ended, and does not come back: it needs a new request")
	if p.get("a2p-ns-team-a") != nil {
		t.Error("the namespace was made again")
	}
	// Another one of the same name is another one.
	p.push(0, team, "")
	p.push(0, team, namespace("team-a", uid(2), 5, 1))
	p.says(uid(2), whole)
	p.must(0, "finish")
	p.says(a, ended)
	p.pods("5")
}

func TestOneOfTwoFails(t *testing.T) {
	p := newProject(t)
	p.when(func(call string) int {
		if call == "POST /api/v1/namespaces/a2p-ns-team-a/resourcequotas" {
			return 403
		}
		return 0
	})
	log := p.push(1, file("team-a"), namespace("team-a", uid(1), 5, 1), file("team-b"), namespace("team-b", uid(2), 5, 1))
	p.says(uid(1), "failed, limit_range=matching working, namespace=matching working, resource_quota=absent, …")
	p.says(uid(2), whole)
	if !strings.Contains(log, "apply: 1 of 2") {
		t.Error(log)
	}
	p.when(nil)
	p.must(0, "apply", "--before="+zeros)
	p.says(uid(1), whole)
}

// What holds data exists, and Terraform was told that making it failed: it is not made again.
func TestMadeAndReportedAsFailed(t *testing.T) {
	p := newProject(t)
	team, a := file("team-a"), uid(1)
	p.push(0, team, namespace("team-a", a, 5, 1))
	p.states[a] = bytes.ReplaceAll(p.states[a], []byte(`"schema_version"`), []byte(`"status": "tainted", "schema_version"`))
	p.merge(0, 0, []string{team, namespace("team-a", a, 10, 1)})
	p.says(a, whole)
	p.pods("10")
	if p.wrote("DELETE /api/v1/namespaces/a2p-ns-team-a") != 2 || p.wrote("POST /api/v1/namespaces") != 5 {
		t.Errorf("what holds no data is made again, and the namespace is not: %q", p.writes)
	}
}

// The table of releases in the design.
func TestReleases(t *testing.T) {
	team, a := file("team-a"), uid(1)
	gone := func(p *project) {
		p.Helper()
		p.says(a, ended)
		if p.get("a2p-ns-team-a") != nil {
			p.Error("the namespace is still there")
		}
	}
	// killed makes a job of a creation that is killed once the namespace exists.
	killed := func(p *project) {
		p.Setenv("TMPDIR", p.TempDir())
		p.when(func(call string) int {
			if call == "POST /api/v1/namespaces/a2p-ns-team-a/resourcequotas" {
				// With its provider, which would live on.
				found, _ := exec.Command("pgrep", "-f", "--", "-chdir="+os.Getenv("TMPDIR")).Output()
				pids := strings.Fields(string(found))
				children, _ := exec.Command("pgrep", "--parent", strings.Join(pids, ",")).Output()
				_ = exec.Command("kill", append(append([]string{"-KILL"}, pids...), strings.Fields(string(children))...)...).Run()
				return 403
			}
			return 0
		})
		p.push(1, team, namespace("team-a", a, 5, 1))
		p.when(nil)
		if p.get("a2p-ns-team-a") == nil || p.locks[a] == nil || p.states[a] != nil {
			p.Fatalf("the job was not killed between: %v, %s, %s", p.get("a2p-ns-team-a"), p.locks[a], p.states[a])
		}
	}
	for _, c := range []struct {
		name string
		do   func(p *project)
	}{
		{"never applied", func(p *project) {
			before := p.commit(team, namespace("team-a", a, 5, 1))
			p.must(0, "apply", "--before="+before, "--commit="+p.commit(team, ""))
			gone(p)
			// The job of the creation, run again.
			p.must(0, "apply", "--before="+before+"^", "--commit="+before)
			gone(p)
			if n := p.wrote("POST /api"); n != 0 {
				p.Errorf("%d objects were made", n)
			}
		}},
		{"refused by every job", func(p *project) {
			p.push(1, team, strings.Replace(namespace("team-a", a, 5, 1), `"pods": 5`, `"pods": "${file(\"/etc/passwd\")}"`, 1))
			p.says(a, "failed, "+team+": $.parameters.pods…")
			p.push(0, team, "")
			gone(p)
		}},
		{"state lost", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			delete(p.states, a)
			p.push(0, team, "")
			gone(p)
		}},
		{"never carried out", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.commit(team, "")
			p.must(0, "refresh")
			p.must(0, "finish")
			gone(p)
		}},
		{"put back before it was carried out", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.commit(team, "")
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.says(a, whole)
			p.must(0, "finish")
			p.pods("5")
		}},
		{"refused by the provider", func(p *project) {
			// The quota protects what is there until it is gone, and an annotation is a lock.
			p.version(99, "root.json", `"loss"`, `"forget": ["kubernetes_resource_quota_v1.this"], "prepare": true, "loss"`,
				"main.tf", "    uid           = string", "    uid           = string\n    releasing     = bool",
				"main.tf", `labels      = { "app.kubernetes.io/managed-by" = "terraform" }`, `labels      = { "app.kubernetes.io/managed-by" = "terraform", locked = var.capacity.releasing ? "no" : "yes" }`)
			p.push(0, team, namespace("team-a", a, 5, 99))
			p.when(func(call string) int {
				if labels := p.get("a2p-ns-team-a")["metadata"].(object)["labels"].(object); strings.HasPrefix(call, "DELETE /api/v1/namespaces/a2p-ns-team-a/resourcequotas") {
					p.Error("the quota was removed")
				} else if call == "DELETE /api/v1/namespaces/a2p-ns-team-a" {
					if labels["locked"] != "no" {
						p.Error("the lock was not taken off")
					}
					return 403
				}
				return 0
			})
			p.push(1, team, "")
			p.says(a, "failed, namespace=different working, …")
			p.pods("5")
			if log := p.must(0, "finish"); !strings.Contains(log, "Not ended yet:\n"+a) {
				p.Error(log)
			}
			p.says(a, "failed, …")
			p.when(nil)
			p.must(0, "finish")
			gone(p)
		}},
		{"in use", func(p *project) {
			attachment := `{"format": 2, "uid": "` + a + `"}` // what nobody understands can be a user too
			p.push(0, team, namespace("team-a", a, 5, 1), "capacity/argocd/local/attachment/x.json", attachment)
			p.push(1, team, "")
			p.says(a, "failed, namespace.team-a is in use by capacity/argocd/local/attachment/x.json: nothing is removed")
			p.pods("5")
			p.commit("capacity/argocd/local/attachment/x.json", "")
			p.must(0, "finish")
			gone(p)
		}},
		{"removed by a job that could not say so, and put back", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			var removed atomic.Bool
			p.when(func(call string) int {
				if call == "DELETE /api/v1/namespaces/a2p-ns-team-a" {
					removed.Store(true)
				} else if removed.Load() && call == "GET /apis/apiextensions.k8s.io/v1/customresourcedefinitions" {
					return 503
				}
				return 0
			})
			p.push(1, team, "")
			p.when(nil)
			// Its data are gone, so an empty one with the same id would be a lie.
			p.push(1, team, namespace("team-a", a, 5, 1))
			p.says(a, "failed, limit_range=absent, namespace=absent, resource_quota=absent, kubernetes_namespace_v1.this held data and was deleted: it is not made again, that needs a release and a new request")
			p.push(0, team, "")
			gone(p)
		}},
		{"unreadable when it was removed", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(1, team, namespace("team-a", a, 5, 1)+"}")
			p.pods("5")
			p.push(0, team, "")
			gone(p)
			if log := p.push(1, file("team-b"), "{"); !strings.Contains(log, file("team-b")+" has no uid") {
				p.Error(log)
			}
			if log := p.push(1, file("team-b"), ""); !strings.Contains(log, file("team-b")+" was removed, and never had a uid") {
				p.Error(log)
			}
		}},
		{"unreadable when it was removed, and never carried out", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.commit(team, "{")
			p.commit(team, "")
			p.must(0, "finish")
			gone(p)
		}},
		{"in use by one of format 1", func(p *project) {
			attachment, err := os.ReadFile("../../internal/capacity/testdata/files/platform/a2p-attachments/x0.json")
			if err != nil {
				p.Fatal(err)
			}
			p.push(0, file("n"), namespace("n", a, 5, 1), "platform/a2p-attachments/x0.json", string(attachment))
			p.push(1, file("n"), "")
			p.says(a, "failed, namespace.n is in use by platform/a2p-attachments/x0.json: nothing is removed")
		}},
		{"name of somebody else", func(p *project) {
			p.objects["/api/v1/namespaces/a2p-ns-team-a"] = object{"kind": "Namespace", "apiVersion": "v1", "metadata": object{"name": "a2p-ns-team-a"}}
			p.push(1, team, namespace("team-a", a, 5, 1))
			p.says(a, "failed, kubernetes_namespace_v1.this exists and is not of this Capacity: nothing is changed")
			p.must(0, "refresh")
			p.says(a, "succeeded, limit_range=absent, namespace=different working, resource_quota=absent")
			p.push(0, team, "")
			p.says(a, ended)
			if p.get("a2p-ns-team-a") == nil {
				p.Error("the namespace of somebody else was removed")
			}
		}},
		{"somebody else has the name since", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.get("a2p-ns-team-a")["metadata"].(object)["annotations"].(object)["a2p.chussenot.github.io/uid"] = uid(9)
			p.push(1, team, "")
			p.says(a, "failed, kubernetes_namespace_v1.this exists and is not of this Capacity: nothing is changed")
			p.pods("5")
		}},
	} {
		t.Run(c.name, func(t *testing.T) { c.do(newProject(t)) })
	}
	// These set a variable of the process, so they run by themselves.
	for _, released := range []bool{false, true} {
		t.Run(fmt.Sprintf("killed, released %t", released), func(t *testing.T) {
			p := unparallel(t)
			killed(p)
			p.must(1, "apply", "--before="+zeros)
			p.says(a, "failed, limit_range=matching working, namespace=matching working, resource_quota=absent, Error acquiring the state lock")
			p.holds(a, 2*time.Hour)
			p.when(func(call string) int {
				if call != "UNLOCK /state/"+a {
					return 0
				}
				p.when(nil)
				p.free(a) // another job has just done it
				return 409
			})
			if released {
				p.push(0, team, "")
				gone(p)
				return
			}
			p.must(0, "apply", "--before="+zeros)
			p.says(a, whole)
			if n := p.wrote("POST /api/v1/namespaces"); n != 3 {
				t.Errorf("%d objects were made", n)
			}
		})
	}
}

// Whatever commit started a job, it brings what the newest main says.
func TestNewestMain(t *testing.T) {
	team, a := file("team-a"), uid(1)
	// meanwhile lets another job apply 20 pods, once, when the first one makes a call.
	meanwhile := func(p *project, call string) {
		var begun atomic.Bool // the other job makes the same call
		p.when(func(made string) int {
			if made == call && begun.CompareAndSwap(false, true) {
				p.git("", "clone", "--quiet", "origin", "beside")
				j := *p
				j.clone = "beside"
				before := p.git("author", "rev-parse", "HEAD")
				j.must(0, "apply", "--before="+before, "--commit="+p.commit(team, namespace("team-a", a, 20, 1)))
			}
			return 0
		})
	}
	// waiting runs once, while the job of a push waits for a lock that somebody holds who changes nothing.
	waiting := func(p *project, beside func(j *project)) {
		p.holds(a, 0)
		var begun atomic.Bool
		p.when(func(made string) int {
			if made == "LOCK /state/"+a && begun.CompareAndSwap(false, true) {
				p.when(nil)
				p.free(a)
				p.git("", "clone", "--quiet", "origin", "beside")
				j := *p
				j.clone = "beside"
				beside(&j)
				p.holds(a, 0)
				p.when(func(made string) int {
					if made == "LOCK /state/"+a {
						p.free(a)
					}
					return 0
				})
			}
			return 0
		})
	}
	for _, c := range []struct {
		name string
		do   func(p *project)
	}{
		{"changed back while a job waits", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.must(0, "apply") // from here on, nothing to do does not write the state
			waiting(p, func(j *project) {
				j.push(0, team, namespace("team-a", a, 5, 1))
				j.says(a, whole)
			})
			p.push(0, team, namespace("team-a", a, 10, 1))
			p.pods("5")
		}},
		{"put back while the job of its release waits", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.must(0, "apply")
			waiting(p, func(j *project) {
				j.push(0, team, namespace("team-a", a, 5, 1))
				j.says(a, whole)
			})
			p.push(0, team, "")
			p.says(a, whole)
			p.pods("5")
		}},
		{"older pipeline last", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			before := p.git("author", "rev-parse", "HEAD")
			ten := p.commit(team, namespace("team-a", a, 10, 1))
			twenty := p.commit(team, namespace("team-a", a, 20, 1))
			p.must(0, "apply", "--before="+ten, "--commit="+twenty)
			p.must(0, "apply", "--before="+before, "--commit="+ten)
			if d := p.says(a, whole); d.Revision != twenty {
				p.Errorf("the document says %s", d.Revision)
			}
			p.pods("20")
		}},
		{"main moves during the plan", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			meanwhile(p, "GET /api/v1/namespaces/a2p-ns-team-a")
			p.push(0, team, namespace("team-a", a, 10, 1))
			p.pods("20")
			if n := p.wrote("PATCH"); n != 1 {
				p.Errorf("the quota was changed %d times", n)
			}
		}},
		{"the state moves after the second look", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			meanwhile(p, "LOCK /state/"+a)
			p.push(0, team, namespace("team-a", a, 10, 1))
			p.pods("20")
			if n := p.wrote("PATCH"); n != 1 {
				p.Errorf("the quota was changed %d times", n)
			}
		}},
		{"git does not answer", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.commit(team, "")
			if err := os.Rename(filepath.Join(p.dir, "origin"), filepath.Join(p.dir, "away")); err != nil {
				p.Fatal(err)
			}
			for _, command := range []string{"apply", "finish", "refresh"} {
				p.must(1, command)
			}
			p.pods("5")
		}},
		{"git does not answer the second look", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.when(func(string) int {
				_ = os.Rename(filepath.Join(p.dir, "origin"), filepath.Join(p.dir, "away"))
				return 0
			})
			before := p.git("author", "rev-parse", "HEAD")
			p.must(1, "apply", "--before="+before, "--commit="+p.commit(team, ""))
			p.pods("5")
		}},
		{"tag called main", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.git("author", "tag", "main", "HEAD^")
			p.git("author", "push", "--quiet", "origin", "refs/tags/main")
			p.must(0, "apply", "--before="+zeros)
			p.says(a, whole)
			p.must(0, "finish")
			p.pods("5")
		}},
		{"main restored from a backup", func(p *project) {
			// The name was used and released before, and the backup is from before the second Capacity.
			p.push(0, team, namespace("team-a", uid(9), 5, 1))
			backup := p.git("author", "rev-parse", "HEAD")
			p.push(0, team, "")
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.git("author", "reset", "--quiet", "--hard", backup)
			p.git("author", "rm", "--quiet", team)
			p.git("author", "commit", "--quiet", "--message=release")
			p.git("author", "push", "--quiet", "--force", "origin", "HEAD:refs/heads/main")
			p.must(0, "finish")
			p.says(uid(9), ended)
			p.must(0, "apply")
			p.pods("5")
		}},
		{"merged branch", func(p *project) {
			// What a branch made and removed before it was merged was never on main.
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.git("author", "checkout", "--quiet", "-b", "work")
			p.change(team, "")
			p.change(team, namespace("team-a", a, 10, 1), file("team-b"), namespace("team-b", uid(2), 5, 1))
			p.change(file("team-b"), "")
			p.git("author", "checkout", "--quiet", "main")
			p.git("author", "merge", "--quiet", "--no-ff", "--no-edit", "work")
			p.git("author", "push", "--quiet", "origin", "HEAD:refs/heads/main")
			p.must(0, "finish")
			if _, err := os.Stat(filepath.Join(p.dir, "evidence", uid(2)+".json")); err == nil {
				p.Error("a Capacity that was never on main has a document")
			}
			p.must(0, "apply")
			p.pods("10")
		}},
		{"names of two lines", func(p *project) {
			// git reads what it is asked for line by line, so that such a name could hide the files after it. The plan refuses it.
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.merge(1, 0, []string{team, ""}, []string{team, namespace("team-a", a, 5, 1), "capacity/a\n0\n0.json", "{}"})
			p.must(0, "finish")
			p.pods("5")
		}},
		{"id in a file that comes and goes", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(0, "capacity/terraform/zz.json", `{"uid": "`+a+`"}`)
			p.push(0, "capacity/terraform/zz.json", "")
			p.push(0, team, namespace("team-a", a, 6, 1))
			p.pods("6")
			p.push(0, team, "")
			p.says(a, ended)
		}},
		{"another id by two commits of a branch", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.merge(1, 1, []string{team, ""}, []string{team, namespace("team-a", uid(2), 9, 1)})
			p.must(0, "finish")
			p.pods("5")
		}},
		{"what is no file", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			head := p.git("author", "rev-parse", "HEAD")
			for _, name := range []string{"capacity/x.json", file("x")} {
				p.git("author", "update-index", "--add", "--cacheinfo", "160000,"+head+","+name)
			}
			p.git("author", "commit", "--quiet", "--message=other repositories")
			p.git("author", "push", "--quiet", "origin", "HEAD:refs/heads/main")
			if log := p.must(1, "apply"); !strings.Contains(log, file("x")+" has no uid") {
				p.Error(log)
			}
			p.says(a, whole)
			p.must(0, "refresh")
		}},
		{"documents in the repository", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			forged := filepath.Join(p.dir, "evidence", uid(7)+".json")
			forge := func() {
				if err := os.WriteFile(forged, []byte("{}"), 0o600); err != nil {
					p.Fatal(err)
				}
			}
			forge()
			p.must(0, "refresh")
			if _, err := os.Stat(forged); err == nil {
				p.Error("a document that was in the repository is published")
			}
			p.says(a, whole)
			forge()
			p.place = "{"
			p.must(1, "refresh")
			if _, err := os.Stat(forged); err == nil {
				p.Error("a job that could not begin publishes a document that was in the repository")
			}
		}},
		{"another id in the same file", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(1, team, namespace("team-a", uid(2), 9, 1))
			p.says(uid(2), "failed, "+team+" was the file of another Capacity: remove that one first")
			p.must(0, "finish")
			p.pods("5")
			// Until somebody corrects it.
			if log := p.push(1, team, namespace("team-a", a, 6, 1)); !strings.Contains(log, "main has no file of "+uid(2)) {
				p.Error(log)
			}
			p.says(a, whole)
			p.pods("6")
		}},
		{"moved", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(1, team, "", file("team-b"), namespace("team-b", a, 5, 1))
			p.says(a, "failed, "+file("team-b")+" was moved from "+team+": a Capacity keeps its file")
			p.must(0, "finish")
			p.pods("5")
			p.push(0, team, namespace("team-a", a, 6, 1), file("team-b"), "")
			p.pods("6")
		}},
		{"two files", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(1, file("team-b"), namespace("team-b", a, 5, 1))
			p.says(a, "failed, "+team+" and "+file("team-b")+" are both for "+a)
			// Without the copy it is as before.
			p.push(0, file("team-b"), "", team, namespace("team-a", a, 5, 1))
			p.push(1, team, namespace("team-a", a, 6, 1), "terraform/platform/capacity/team-a.json", "{}")
			p.says(a, "failed, "+team+" and terraform/platform/capacity/team-a.json are both for namespace.team-a")
			p.pods("5")
		}},
		{"file of another agent's Capacity", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.push(0, team, "")
			p.push(0, team, namespace("team-a", uid(2), 5, 1))
			p.states[a] = nil
			taken := strings.Replace(namespace("team-a", uid(2), 9, 1), owner, other, 1)
			p.push(1, team, taken)
			p.says(uid(2), "failed, the state of this uid belongs to another Capacity")
			delete(p.states, uid(2))
			p.must(1, "apply")
			p.says(uid(2), "failed, kubernetes_limit_range_v1.this exists and is not of this Capacity: nothing is changed")
			p.pods("5")
		}},
		{"file that names nothing", func(p *project) {
			if log := p.push(1, team, `{"format": 2}`, file("team-b"), namespace("team-b", a, 5, 1)); !strings.Contains(log, team+" has no uid") {
				p.Error(log)
			}
			p.says(a, whole)
			if log := p.must(1, "apply"); !strings.Contains(log, team+" has no uid") {
				p.Error(log)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) { c.do(newProject(t)) })
	}
}

func TestLooks(t *testing.T) {
	team, a := file("team-a"), uid(1)
	for _, c := range []struct {
		name string
		do   func(p *project)
	}{
		{"changed by hand", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.get(quota)["spec"].(object)["hard"].(object)["pods"] = "50"
			p.must(0, "refresh")
			p.says(a, "succeeded, limit_range=matching working, namespace=matching working, resource_quota=different working")
			p.pods("50")
			p.must(0, "apply")
			p.pods("5")
		}},
		{"deleted by hand", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			delete(p.objects, "/api/v1/namespaces/a2p-ns-team-a")
			delete(p.objects, "/api/v1/namespaces/"+quota)
			delete(p.objects, "/api/v1/namespaces/a2p-ns-team-a/limitranges/defaults")
			p.push(1, file("team-b"), namespace("team-b", uid(2), 5, 1), team, namespace("team-a", a, 6, 1))
			p.says(a, "failed, limit_range=absent, namespace=absent, resource_quota=absent, kubernetes_namespace_v1.this held data and was deleted: it is not made again, that needs a release and a new request")
			p.says(uid(2), whole)
			p.must(0, "refresh")
			p.says(a, "succeeded, limit_range=absent, namespace=absent, resource_quota=absent")
			p.push(0, team, "")
			p.says(a, ended)
		}},
		{"state lost", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			delete(p.states, a)
			writes := p.wrote("")
			if log := p.must(0, "refresh"); !strings.Contains(log, "kubernetes_namespace_v1.this exists and is not in the state") {
				p.Error(log)
			}
			if p.says(a, whole); p.wrote("") != writes {
				p.Error("a look has written")
			}
			p.push(0, team, namespace("team-a", a, 6, 1))
			p.says(a, whole)
			p.pods("6")
		}},
		{"versions", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			p.version(99, "main.tf", "name = var.capacity.resource_name", `name = "${var.capacity.resource_name}-new"`)
			p.must(0, "refresh")
			p.says(a, whole)
			p.push(1, team, namespace("team-a", a, 5, 99))
			p.says(a, "failed, limit_range=different working, namespace=different working, resource_quota=different working, kubernetes_namespace_v1.this holds data, and this would remove it: that needs a release and a new request")
			p.push(1, team, namespace("team-a", a, 5, 3))
			p.says(a, "failed, the image has no version 3 of the root module for a namespace")
			p.push(1, team, "")
			p.says(a, "failed, the image has no version 3 of the root module for a namespace")
			p.pods("5")
		}},
		{"exists and does not work", func(p *project) {
			p.version(99, "main.tf", "value       = {}", `value       = { "kubernetes_namespace_v1.this" = "broken", "kubernetes_limit_range_v1.this" = "pending" }`)
			p.push(0, team, namespace("team-a", a, 5, 99))
			p.says(a, "succeeded, limit_range=matching pending, namespace=matching broken, resource_quota=matching working")
		}},
		{"sensitive", func(p *project) {
			p.version(99, "main.tf", "locals {", `variable "hidden" {
  type      = string
  sensitive = true
  default   = "in-a-variable"
}

resource "kubernetes_secret_v1" "this" {
  metadata {
    name        = "this"
    namespace   = kubernetes_namespace_v1.this.metadata[0].name
    annotations = { hidden = var.hidden }
  }
  data = { hidden = nonsensitive("in-an-attribute") }
}

locals {`)
			log := p.push(0, team, namespace("team-a", a, 5, 99))
			p.says(a, whole+", secret=matching working")
			document, err := os.ReadFile(filepath.Join(p.dir, "evidence", a+".json"))
			if err != nil {
				p.Fatal(err)
			}
			p.push(0, team, namespace("team-a", a, 6, 99))
			log += string(document) + p.must(0, "refresh") + p.push(0, team, "")
			if strings.Contains(log, "in-a-variable") || strings.Contains(log, "in-an-attribute") {
				p.Error(log)
			}
		}},
		{"another account", func(p *project) {
			p.push(0, team, namespace("team-a", a, 5, 1))
			right := p.place
			p.place = strings.Replace(right, `"account": "", "region": ""`, `"account": "2", "region": "west"`, 1)
			p.push(1, team, "")
			p.says(a, `failed, the file means the account "" and the region "", and the placement local is "2" and "west" here`)
			p.pods("5")
			// The file and the pipelines agree, and the identity of the job is of another account.
			p.push(1, file("team-b"), strings.Replace(namespace("team-b", uid(2), 5, 1), `"parameters"`, `"target": {"account": "2", "region": "west"}, "parameters"`, 1))
			p.says(uid(2), `failed, the identity of the job is in the account "", and the placement local in "2"`)
			p.place = strings.Replace(right, "/state/{uid}", "/state/all", 1)
			p.place = strings.ReplaceAll(p.place, "{uid}", "all")
			p.must(0, "finish")
			p.says(a, "failed, the backend of the placement has no {uid}: every Capacity would have the same state")
			p.pods("5")
		}},
		{"shards", func(p *project) {
			files := []string{}
			for n := range 4 {
				files = append(files, file("team-"+string(rune('a'+n))), namespace("team-"+string(rune('a'+n)), fmt.Sprintf("cap-%08x%024x", n, 0), 5, 1))
			}
			p.commit(files...)
			for part, want := range []string{"refresh: 2 of 2", "refresh: 1 of 1", "refresh: 1 of 1"} {
				if log := p.must(0, "refresh", fmt.Sprintf("--shard=%d/3", part+1)); !strings.Contains(log, want) {
					p.Error(log)
				}
			}
			p.must(1, "refresh", "--shard=4/3")
		}},
	} {
		t.Run(c.name, func(t *testing.T) { c.do(newProject(t)) })
	}
}

// A merge request is planned as main will be after it, and nothing is written.
func TestPlan(t *testing.T) {
	p := newProject(t)
	team, a, attachment := file("team-a"), uid(1), "capacity/argocd/local/attachment/x.json"
	const crossplane, onGCP = "capacity/crossplane-aws/aws-dev-eu/", "capacity/crossplane-gcp/gcp-dev-eu/"
	p.push(0, team, namespace("team-a", a, 5, 1), file("team-b"), namespace("team-b", uid(2), 5, 1), attachment, `{"uid": "`+uid(2)+`"}`,
		file("team-d"), namespace("team-d", uid(6), 5, 1), crossplane+"access/encoder.json", onCrossplane(t, "aws", "access", "encoder", uid(7)))
	writes := p.wrote("")
	for _, c := range []struct {
		name  string
		code  int
		want  string
		files []string
	}{
		{"creation", 0, "Plan: 3 to add, 0 to change, 0 to destroy.", []string{file("team-c"), namespace("team-c", uid(3), 5, 1)}},
		{"change", 0, "Plan: 0 to add, 1 to change, 0 to destroy.", []string{team, namespace("team-a", a, 6, 1)}},
		{"release", 0, "namespace.team-a will be released. The namespace is removed with everything in it.", []string{team, ""}},
		{"release that destroys", 0, "Plan: 0 to add, 0 to change, 3 to destroy.", []string{team, ""}},
		{"release of what is in use", 1, "namespace.team-b is in use by " + attachment, []string{file("team-b"), ""}},
		{"both", 0, "Plan: 0 to add, 0 to change, 3 to destroy.", []string{file("team-b"), "", attachment, ""}},
		{"another id", 1, team + " was the file of another Capacity", []string{team, namespace("team-a", uid(4), 5, 1)}},
		{"moved", 1, file("team-c") + " was moved from " + team, []string{team, "", file("team-c"), namespace("team-c", a, 5, 1)}},
		{"same id", 1, "are both for " + a, []string{file("team-c"), namespace("team-c", a, 5, 1)}},
		{"same id in a file of Argo CD", 1, "plan: 0 of 0", []string{"capacity/argocd/local/redis/x.json", argo(t, "x", a)}},
		{"same id in a file of Crossplane", 1, "are both for " + a, []string{crossplane + "object-storage/x.json", onCrossplane(t, "aws", "object-storage", "x", a)}},
		{"storage by Crossplane", 0, "plan: 0 of 0", []string{crossplane + "object-storage/x.json", onCrossplane(t, "aws", "object-storage", "x", uid(8))}},
		{"same id in a file of Crossplane, in Google Cloud", 1, "are both for " + a, []string{onGCP + "access/x.json", onCrossplane(t, "gcp", "access", "x", a)}},
		{"storage by Crossplane in Google Cloud", 0, "plan: 0 of 0", []string{onGCP + "object-storage/x.json", onCrossplane(t, "gcp", "object-storage", "x", uid(8))}},
		{"another name in the file", 1, crossplane + "object-storage/y.json is not a file that a2p writes", []string{crossplane + "object-storage/y.json", onCrossplane(t, "aws", "object-storage", "x", uid(8))}},
		{"another ending", 1, crossplane + "object-storage/x.yaml is not a file that a2p writes", []string{crossplane + "object-storage/x.yaml", onCrossplane(t, "aws", "object-storage", "x", uid(8))}},
		{"another depth", 1, "capacity/argocd/x.json is not a file that a2p writes", []string{"capacity/argocd/x.json", argo(t, "x", uid(8))}},
		{"another engine", 1, "capacity/other/local/redis/x.json is not a file that a2p writes", []string{"capacity/other/local/redis/x.json", argo(t, "x", uid(8))}},
		{"text for people, and a file that goes", 0, "plan: 0 of 0", []string{crossplane + "README.md", "other", crossplane + "access/encoder.json", ""}},
		{"release of the namespace of a grant", 1, "namespace.team-d is in use by " + crossplane + "access/encoder.json", []string{file("team-d"), ""}},
		{"no JSON", 1, file("team-c") + " has no uid", []string{file("team-c"), "{"}},
		{"nothing of Terraform", 0, "plan: 0 of 0", []string{"README.md", "other"}},
	} {
		p.git("author", "checkout", "--quiet", "-B", "work", "main")
		p.change(c.files...)
		p.git("author", "push", "--quiet", "--force", "origin", "work")
		commit := p.git("author", "rev-parse", "HEAD")
		p.git("author", "checkout", "--quiet", "main")
		p.git("job", "fetch", "--quiet", "origin", "work")
		if log := p.must(c.code, "plan", "--commit="+commit); !strings.Contains(log, c.want) {
			t.Errorf("%s: the log does not say %q:\n%s", c.name, c.want, log)
		}
	}
	if p.wrote("") != writes {
		t.Error("a plan has written")
	}
}

// What a merge does can be more than what the branch seems to change, and less than what tells it from main.
func TestPlanOfAMerge(t *testing.T) {
	p := newProject(t)
	mine, old := file("mine"), p.git("author", "rev-parse", "HEAD")
	p.push(0, file("victim"), strings.Replace(namespace("victim", uid(1), 5, 1), owner, other, 1))
	victims := p.git("author", "rev-parse", "HEAD")
	plan := func(code int, commit string, wants ...string) {
		p.Helper()
		p.git("author", "push", "--quiet", "--force", "origin", commit+":refs/heads/work")
		p.git("author", "checkout", "--quiet", "main")
		p.git("job", "fetch", "--quiet", "origin", "work")
		log := p.must(code, "plan", "--commit="+commit)
		for _, want := range wants {
			if !strings.Contains(log, want) {
				p.Errorf("the log does not say %q:\n%s", want, log)
			}
		}
	}
	// A branch that lacks what main got since is no release of it.
	p.git("author", "checkout", "--quiet", "-B", "one", old)
	p.change(mine, namespace("mine", uid(2), 5, 1))
	first := p.git("author", "rev-parse", "HEAD")
	plan(0, first, "Plan: 3 to add, 0 to change, 0 to destroy.", "plan: 1 of 1")

	p.git("author", "merge", "--quiet", "--no-ff", "--no-edit", "one")
	p.git("author", "push", "--quiet", "origin", "HEAD:refs/heads/main")
	p.must(0, "apply")
	// The next one says that it knows the file of the other agent, and lacks it. Seen from its newest base it has one line more.
	p.git("author", "checkout", "--quiet", "-B", "two", first)
	p.change(mine, namespace("mine", uid(2), 6, 1))
	plan(1, p.git("author", "commit-tree", "HEAD^{tree}", "-p", first, "-p", victims, "-m", "more pods"),
		"namespace.victim will be released", "Plan: 0 to add, 0 to change, 3 to destroy.", "the branch has merges")

	p.push(0, mine, namespace("mine", uid(2), 7, 1))
	p.git("author", "checkout", "--quiet", "two")
	plan(1, p.git("author", "rev-parse", "HEAD"), "it cannot be merged")
}

// A job ends before GitLab does it, so that it gives back its lock and keeps its documents.
func TestTimeLimit(t *testing.T) {
	p := newProject(t)
	a := uid(1)
	p.push(0, file("team-a"), namespace("team-a", a, 5, 1))
	p.limit = "5s"
	p.when(func(call string) int {
		if strings.HasPrefix(call, "PATCH") {
			time.Sleep(6 * time.Second)
		}
		return 0
	})
	if log := p.push(1, file("team-a"), namespace("team-a", a, 6, 1)); !strings.Contains(log, "the job was stopped after 0 of 1") {
		t.Error(log)
	}
	if p.locks[a] != nil {
		t.Errorf("the lock stays: %s", p.locks[a])
	}
}

// argo is a file of the module argocd in format 2.
func argo(t *testing.T, name, uid string) string {
	o := modules.Order(capacity.Lookup("redis"), name, capacity.Way{Module: "argocd", Format: 2, Placement: "local"})
	o.UID, o.Owner, o.Parameters = uid, owner, capacity.Parameters{"plan": "small"}
	o.Settings = &capacity.Settings{Placement: []byte(`{"project": "p", "repository": "http://gitlab.example.com/a/b.git", "revision": "main"}`), Offering: capacity.Parameters{"memory_mib": 64, "storage_mib": 512}}
	content, err := modules.Named("argocd").Render(o)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// onCrossplane is a file of the module for that cloud. An access is for a storage that is not on main, and for team-d.
func onCrossplane(t *testing.T, cloud, kind, name, uid string) string {
	o := modules.Order(capacity.Lookup(kind), name, capacity.Way{Module: "crossplane-" + cloud, Format: 2, Placement: cloud + "-dev-eu"})
	o.Placement.Account, o.Placement.Region = "111122223333", "eu-west-1"
	o.UID, o.Owner, o.Parameters = uid, owner, capacity.Parameters{"plan": "standard"}
	o.Settings = &capacity.Settings{Placement: []byte(`{"project": "p", "repository": "http://gitlab.example.com/a/b.git", "revision": "main"}`), Offering: capacity.Parameters{"expire_noncurrent_days": 30}}
	if kind == "access" {
		o.Parameters = capacity.Parameters{"service": "object-storage.stems", "namespace": "team-d", "service_account": "encoder", "role": "read-only"}
		o.Settings.Service, o.Settings.Offering = "cap-0123456789abcdef0123456789abcdef", nil
	}
	if cloud == "gcp" {
		o.Settings.Placement = []byte(`{"project": "p", "repository": "http://gitlab.example.com/a/b.git", "revision": "main", "audience": "a2p-dev.svc.id.goog", "number": "210987654321"}`)
		if kind == "object-storage" {
			o.Settings.Offering["soft_delete_days"] = 7
		}
	}
	content, err := modules.Named("crossplane-" + cloud).Render(o)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// The state of a new Capacity in a cluster would be written by a mere plan.
func TestStateInACluster(t *testing.T) {
	var asked string
	j := &job{command: "plan", stateExists: func(_ context.Context, namespace, name string) (bool, error) {
		asked = namespace + "/" + name
		return asked == "terraform/tfstate-default-"+uid(1)+"-state", nil
	}}
	j.place.Terraform.Backend = []byte(`{"kubernetes": {"namespace": "terraform", "secret_suffix": "{uid}-state"}}`)
	for _, c := range []struct{ command, uid, want string }{
		{"plan", uid(1), "kubernetes"}, {"refresh", uid(2), "local"}, {"plan", uid(2), "local"}, {"apply", uid(2), "kubernetes"}, {"finish", uid(2), "kubernetes"},
	} {
		j.command = c.command
		if o, err := j.backend(t.Context(), root{}, c.uid); err != nil || o[c.want] == nil {
			t.Errorf("%s of %s: %v, %v", c.command, c.uid, o, err)
		}
	}
}

// So would that of one in a bucket of Google Cloud, which refuses the identity that only looks.
func TestStateOnGCP(t *testing.T) {
	t.Parallel()
	dir, err := unpacked("gcp/object-storage/1")
	if err != nil {
		t.Fatal(err)
	}
	status := http.StatusOK
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if r.URL.Path != "/storage/v1/b/a2p-state/o" || r.Header.Get("Authorization") != "Bearer of-the-job" {
			t.Errorf("asked for %s", r.URL)
		}
		if r.URL.Query().Get("prefix") == uid(1)+"/default.tfstate" { // which is that of a former version of a backup too
			fmt.Fprintf(w, `{"kind": "storage#objects", "items": [{"name": "%[1]s/default.tfstate", "bucket": "a2p-state"}, {"name": "%[1]s/default.tfstate.old", "bucket": "a2p-state"}]}`, uid(1))
			return
		}
		fmt.Fprint(w, `{"kind": "storage#objects", "items": [{"name": "another/default.tfstate", "bucket": "a2p-state"}]}`)
	}))
	defer google.Close()
	j := &job{providers: dir, log: t.Output(), jobLimit: time.Hour, lockWait: time.Second}
	j.place.Terraform.Backend = []byte(`{"gcs": {"bucket": "a2p-state", "prefix": "{uid}"}}`)
	j.place.Terraform.Provider = object{"google": object{"storage_custom_endpoint": google.URL + "/storage/v1/", "access_token": "of-the-job", "project": "a2p-dev"}}
	module := root{dir: filepath.Join(sources, "gcp/object-storage/1")}
	for _, c := range []struct{ command, uid, want string }{
		{"plan", uid(1), "gcs"}, {"refresh", uid(2), "local"}, {"apply", uid(2), "gcs"},
	} {
		j.command = c.command
		if o, err := j.backend(t.Context(), module, c.uid); err != nil || o[c.want] == nil {
			t.Errorf("%s of %s: %v, %v", c.command, c.uid, o, err)
		}
	}
	// Not to be asked is not to be absent.
	status, j.command = http.StatusForbidden, "plan"
	if o, err := j.backend(t.Context(), module, uid(1)); err == nil {
		t.Errorf("without a right to list: %v", o)
	}
}

// The pool of the pipelines says whose pods are meant. What a2p tells the pods has to be of the same.
func TestPoolOfAnAccess(t *testing.T) {
	const pools = "projects/123456789012/locations/global/workloadIdentityPools/"
	for name, tt := range map[string]struct {
		command, kind, pool string
		release, refused    bool
	}{
		"the same":            {command: "apply", kind: "access", pool: pools + "a2p-clusters"},
		"another":             {command: "apply", kind: "access", pool: pools + "a2p-others", refused: true},
		"another, planned":    {command: "plan", kind: "access", pool: pools + "a2p-others", refused: true},
		"none":                {command: "apply", kind: "access", refused: true},
		"another, looked at":  {command: "refresh", kind: "access", pool: pools + "a2p-others"},
		"another, released":   {command: "apply", kind: "access", pool: pools + "a2p-others", release: true},
		"a storage, for none": {command: "apply", kind: "object-storage", pool: pools + "a2p-others"},
	} {
		j := &job{command: tt.command, place: place{Provider: "gcp", Account: "a2p-dev", Region: "europe-west1", Workloads: object{"pool": tt.pool}}}
		w := &wish{release: tt.release, request: terraform.Request{Kind: tt.kind, Target: &terraform.Target{
			Account: "a2p-dev", Region: "europe-west1", Audience: "//iam.googleapis.com/" + pools + "a2p-clusters/providers/a2p-dev",
		}}}
		if err := j.inPlace(w); (err != nil) != tt.refused {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What a project has among its variables does not come before what the job says.
func TestEnvironmentOfTerraform(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "terraform"), []byte("#!/bin/sh\nenv\n"), 0o700); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("AWS_ACCESS_KEY_ID", "a-key-of-the-project")
	t.Setenv("GOOGLE_CREDENTIALS", "a-key-of-the-project")
	t.Setenv("TF_VAR_capacity", "another")
	said, err := workspace{dir: bin, log: t.Output(), env: []string{"AWS_ROLE_ARN=arn"}}.run(t.Context(), "plan")
	if err != nil || strings.Contains(string(said), "a-key-of-the-project") || strings.Contains(string(said), "TF_VAR_capacity") || !strings.Contains(string(said), "AWS_ROLE_ARN=arn\n") {
		t.Errorf("%s, %v", said, err)
	}
}

// With the check of files switched off, a value is text all the same.
func TestExpressionIsText(t *testing.T) {
	const value = `${file("/etc/hostname")}`
	w := workspace{dir: t.TempDir(), log: t.Output()}
	config := object{"output": object{"said": object{"value": "${var.capacity.name}"}}}
	empty := filepath.Join(t.TempDir(), "empty.hcl")
	if err := errors.Join(os.WriteFile(empty, nil, 0o600), w.write(config, object{"name": value}, empty)); err != nil {
		t.Fatal(err)
	}
	p, err := w.plan(t.Context(), "plan")
	var said string
	if err := errors.Join(err, p.Values.Outputs.read("said", &said)); err != nil || said != value {
		t.Errorf("Terraform says %q, %v", said, err)
	}
}

func TestIdentity(t *testing.T) {
	claims := `{"aud": "a2p:local:plan", "sub": "job_project_id:7:ref_protected:true", "user_email": "x@example.com"}`
	var log bytes.Buffer
	j := &job{log: &log}
	j.identity("")
	j.identity("head." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".signature")
	if want := "identity: audience a2p:local:plan, subject job_project_id:7:ref_protected:true\n"; log.String() != want {
		t.Errorf("the log says %q", &log)
	}
}

// Which role a command takes, and that no other one can be meant.
func TestSession(t *testing.T) {
	roles := map[string]string{"plan": "arn:aws:iam::111122223333:role/a2p-plan", "apply": "arn:aws:iam::111122223333:role/a2p-apply"}
	for command, role := range map[string]string{"plan": "plan", "refresh": "plan", "apply": "apply", "finish": "apply"} {
		j := &job{command: command, placement: "aws-dev-eu", place: place{Provider: "aws", Account: "111122223333", Roles: roles}}
		end, err := j.session("a.b.c", "42")
		if err != nil || len(j.env) != 3 || j.env[0] != "AWS_ROLE_ARN="+roles[role] || j.env[2] != "AWS_ROLE_SESSION_NAME=a2p-42-"+command {
			t.Fatalf("%s: %v, %v", command, j.env, err)
		}
		file := strings.TrimPrefix(j.env[1], "AWS_WEB_IDENTITY_TOKEN_FILE=")
		info, err := os.Stat(file)
		if content, _ := os.ReadFile(file); err != nil || string(content) != "a.b.c" || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: the file of the token has %q, %v, %v", command, content, info, err)
		}
		if end(); exec.Command("test", "-e", file).Run() == nil {
			t.Errorf("%s: the token is left", command)
		}
	}
	for name, tt := range map[string]struct {
		place           place
		token, pipeline string
	}{
		"no role":            {place{Provider: "aws", Account: "111122223333"}, "a.b.c", "42"},
		"of another account": {place{Provider: "aws", Account: "999999999999", Roles: roles}, "a.b.c", "42"},
		"of any account":     {place{Provider: "aws", Roles: roles}, "a.b.c", "42"},
		"no token":           {place{Provider: "aws", Account: "111122223333", Roles: roles}, "", "42"},
		"no pipeline":        {place{Provider: "aws", Account: "111122223333", Roles: roles}, "a.b.c", ""},
		"another cloud":      {place{Provider: "azure", Account: "111122223333", Roles: roles}, "a.b.c", "42"},
		"no role on GCP":     {place{Provider: "gcp", Account: "a2p-dev", Federation: gitlabOnGCP}, "a.b.c", "42"},
		"another project":    {place{Provider: "gcp", Account: "a2p-dev", Federation: gitlabOnGCP, Roles: map[string]string{"apply": "a2p-apply@a2p-prod.iam.gserviceaccount.com"}}, "a.b.c", "42"},
		"another address":    {place{Provider: "gcp", Account: "a2p-dev", Federation: gitlabOnGCP, Roles: map[string]string{"apply": "x/../y@a2p-dev.iam.gserviceaccount.com"}}, "a.b.c", "42"},
		"no federation":      {place{Provider: "gcp", Account: "a2p-dev", Roles: map[string]string{"apply": "a2p-apply@a2p-dev.iam.gserviceaccount.com"}}, "a.b.c", "42"},
		"no token on GCP":    {place{Provider: "gcp", Account: "a2p-dev", Federation: gitlabOnGCP, Roles: map[string]string{"apply": "a2p-apply@a2p-dev.iam.gserviceaccount.com"}}, "", "42"},
	} {
		j := &job{command: "apply", placement: "aws-dev-eu", place: tt.place}
		if _, err := j.session(tt.token, tt.pipeline); err == nil || j.env != nil {
			t.Errorf("%s: %v, %v", name, j.env, err)
		}
	}
	if j := (&job{command: "apply", place: place{Provider: "kubernetes"}}); true {
		if _, err := j.session("", ""); err != nil || j.env != nil {
			t.Errorf("in the cluster: %v, %v", j.env, err)
		}
	}
}

const gitlabOnGCP = "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-gitlab/providers/gitlab"

// On Google Cloud a file says how to exchange the token, and which service account to be.
func TestSessionOnGCP(t *testing.T) {
	roles := map[string]string{"plan": "a2p-plan@a2p-dev.iam.gserviceaccount.com", "apply": "a2p-apply@a2p-dev.iam.gserviceaccount.com"}
	for command, role := range map[string]string{"plan": "plan", "refresh": "plan", "apply": "apply", "finish": "apply"} {
		j := &job{command: command, placement: "gcp-dev-eu", place: place{Provider: "gcp", Account: "a2p-dev", Roles: roles, Federation: gitlabOnGCP}}
		end, err := j.session("a.b.c", "42")
		if err != nil || len(j.env) != 1 {
			t.Fatalf("%s: %v, %v", command, j.env, err)
		}
		file := strings.TrimPrefix(j.env[0], "GOOGLE_APPLICATION_CREDENTIALS=")
		content, err := os.ReadFile(file)
		var c struct {
			Type     string `json:"type"`
			Audience string `json:"audience"`
			Token    string `json:"subject_token_type"`
			STS      string `json:"token_url"`
			Role     string `json:"service_account_impersonation_url"`
			Source   struct {
				File string `json:"file"`
			} `json:"credential_source"`
		}
		if err := errors.Join(err, capacity.DecodeStrict(content, &c)); err != nil {
			t.Fatal(err)
		}
		token, _ := os.ReadFile(c.Source.File)
		if c.Type != "external_account" || c.Audience != gitlabOnGCP || c.STS != "https://sts.googleapis.com/v1/token" || string(token) != "a.b.c" ||
			c.Role != "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/"+roles[role]+":generateAccessToken" || strings.Contains(string(content), "a.b.c") {
			t.Errorf("%s: %s, and the token %q", command, content, token)
		}
		for _, f := range []string{file, c.Source.File} {
			if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s: %v, %v", command, info, err)
			}
		}
		if end(); exec.Command("test", "-e", file).Run() == nil || exec.Command("test", "-e", c.Source.File).Run() == nil {
			t.Errorf("%s: the token is left", command)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"destroy"}, {"plan", "team-a"}} {
		var out bytes.Buffer
		if code := run(t.Context(), args, &out); code != 2 || !strings.Contains(out.String(), "a2p-terraform refresh") {
			t.Errorf("%v: %d, %s", args, code, &out)
		}
	}
}

// used are the versions of root modules that Capacities can have. A file names its version, so that a new image
// changes nothing: to improve a module, add the next version.
var used = map[string]string{
	// Nothing was made with these before the scenarios aws and gcp: until then they can change.
	"aws/access/1":           "2a1289511711b8185df3ec23fe7ed74b6c970d72ebccda56c92773f393ddb2e9",
	"aws/object-storage/1":   "55e9bb8b0c4f755d279f235948975b8c2193779aa60dfdfae55e4cfae7e52839",
	"gcp/access/1":           "f38cd184be66a70a3105d2a0152cbb3754e07eb35d6b5c4715f8d8757ba1d2e2",
	"gcp/object-storage/1":   "596fcc7f4edc3c1c66b68642532f2336886353848b8427a8d533c7578f99110b",
	"kubernetes/namespace/1": "95f1a1acedae14c981d72c3c728f67fc54be6a448fb6af9492b54b7b31ea9296",
}

func TestVersionsNeverChange(t *testing.T) {
	versions, err := filepath.Glob(filepath.Join(sources, "*/*/*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range versions {
		name, err := filepath.Rel(sources, dir)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.New()
		for _, file := range []string{"main.tf", "root.json", "find/main.tf", ".terraform.lock.hcl"} {
			content, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				t.Fatal(err)
			}
			sum.Write(content)
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != used[name] {
			t.Errorf("%s has changed, or is new: its sum is %s", name, got)
		}
	}
	if len(versions) != len(used) {
		t.Errorf("there are %d versions and not %d: a version that a file names must stay", len(versions), len(used))
	}
}
