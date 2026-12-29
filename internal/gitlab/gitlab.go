// Package gitlab has the few calls the server makes to GitLab. Two of them write: one
// commit on a new branch, and one merge request.
package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/chussenot/a2p/internal/upstream"
)

const (
	mainBranch = "main"
	callLimit  = 10 * time.Second
)

// Project is the one project the server works with.
type Project struct {
	client   upstream.Client
	path     string
	username string
	contains memory[[2]string, bool]
	made     memory[string, time.Time]
	jobs     memory[jobOf, Job]
}

// jobOf is a job of a pipeline that has finished at this time: that it is run again changes the time.
type jobOf struct {
	pipeline int
	updated  int64
	name     string
}

// memory keeps answers of GitLab that cannot change. A full one starts again from nothing.
type memory[K comparable, V any] struct {
	mu    sync.Mutex
	known map[K]V
}

const remembered = 10000

func (m *memory[K, V]) get(k K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.known[k]
	return v, ok
}

func (m *memory[K, V]) put(k K, v V) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.known == nil || len(m.known) >= remembered {
		m.known = map[K]V{}
	}
	m.known[k] = v
}

// New returns the project with this id. username is the server's own account: merge
// requests of other authors are never read.
func New(address string, projectID int, username, tokenFile string) *Project {
	return &Project{
		client: upstream.Client{
			System: "gitlab", URL: address, TokenFile: tokenFile, Header: "PRIVATE-TOKEN",
			HTTP: upstream.HTTPClient(callLimit, http.DefaultTransport.(*http.Transport).Clone()),
		},
		path:     fmt.Sprintf("/api/v4/projects/%d", projectID),
		username: username,
	}
}

func (p *Project) get(ctx context.Context, path string, query url.Values, into any) (http.Header, error) {
	answer, header, err := p.client.Get(ctx, p.path+path, query)
	if err != nil {
		return nil, err
	}
	return header, upstream.Decode(p.path+path, answer, into)
}

// Ping says whether GitLab accepts the server's token.
func (p *Project) Ping(ctx context.Context) error {
	var commit struct{}
	_, err := p.get(ctx, "/repository/commits/"+mainBranch, nil, &commit)
	return err
}

// File returns a file of main, and false when there is none.
func (p *Project) File(ctx context.Context, path string) ([]byte, bool, error) {
	return p.FileOf(ctx, mainBranch, path)
}

// FileOf returns a file of a branch, and false when there is none.
func (p *Project) FileOf(ctx context.Context, branch, path string) ([]byte, bool, error) {
	content, _, err := p.client.Get(ctx, p.path+"/repository/files/"+url.PathEscape(path)+"/raw", url.Values{"ref": {branch}})
	if errors.Is(err, upstream.ErrNotFound) {
		return nil, false, nil
	}
	return content, err == nil, err
}

// pages calls fetch for each page of a list.
func pages(query url.Values, fetch func() (http.Header, int, error)) error {
	query.Set("per_page", "100")
	for page := "1"; page != ""; {
		query.Set("page", page)
		header, n, err := fetch()
		if err != nil {
			return err
		}
		page = header.Get("X-Next-Page")
		if n == 0 {
			return nil
		}
	}
	return nil
}

// list returns all pages of a list.
func list[T any](ctx context.Context, p *Project, path string, query url.Values) ([]T, error) {
	var all []T
	err := pages(query, func() (http.Header, int, error) {
		var page []T
		header, err := p.get(ctx, path, query, &page)
		all = append(all, page...)
		return header, len(page), err
	})
	return all, err
}

// LastCommit returns the last commit of main that git lists for a file, or "".
func (p *Project) LastCommit(ctx context.Context, path string) (string, error) {
	var commits []struct{ ID string }
	_, err := p.get(ctx, "/repository/commits", url.Values{"ref_name": {mainBranch}, "path": {path}, "per_page": {"1"}}, &commits)
	if err != nil || len(commits) == 0 {
		return "", err
	}
	return commits[0].ID, nil
}

// ListedCommit is a commit as GitLab lists it.
type ListedCommit struct {
	ID          string    `json:"id"`
	Message     string    `json:"message"`
	CommittedAt time.Time `json:"committed_date"`
}

// FileCommits returns the commits of main that git lists for a file, the last one first.
func (p *Project) FileCommits(ctx context.Context, path string) ([]ListedCommit, error) {
	return list[ListedCommit](ctx, p, "/repository/commits", url.Values{"ref_name": {mainBranch}, "path": {path}})
}

// Files returns the names of the files in a directory of main. One that does not exist has none.
func (p *Project) Files(ctx context.Context, directory string) ([]string, error) {
	entries, err := list[struct{ Name, Type string }](ctx, p, "/repository/tree", url.Values{"ref": {mainBranch}, "path": {directory}})
	if errors.Is(err, upstream.ErrNotFound) {
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		if e.Type == "blob" {
			names = append(names, e.Name)
		}
	}
	return names, err
}

// Tree returns the paths of all the files under a directory of main.
func (p *Project) Tree(ctx context.Context, directory string) ([]string, error) {
	entries, err := list[struct{ Path, Type string }](ctx, p, "/repository/tree", url.Values{"ref": {mainBranch}, "path": {directory}, "recursive": {"true"}})
	if errors.Is(err, upstream.ErrNotFound) {
		return nil, nil
	}
	var paths []string
	for _, e := range entries {
		if e.Type == "blob" {
			paths = append(paths, e.Path)
		}
	}
	return paths, err
}

// ErrUnknownCommit means that GitLab does not have the commit.
var ErrUnknownCommit = errors.New("GitLab does not have this commit")

// Contains says whether ancestor is commit or one of its ancestors.
func (p *Project) Contains(ctx context.Context, commit, ancestor string) (bool, error) {
	if commit == ancestor {
		return true, nil
	}
	pair := [2]string{commit, ancestor}
	if contains, ok := p.contains.get(pair); ok {
		return contains, nil
	}
	var base struct{ ID string }
	_, err := p.get(ctx, "/repository/merge_base", url.Values{"refs[]": {commit, ancestor}}, &base)
	switch {
	case errors.Is(err, upstream.ErrInvalid):
		return false, ErrUnknownCommit
	case errors.Is(err, upstream.ErrNotFound): // no common ancestor, or no project
		return false, nil
	case err != nil:
		return false, err
	}
	p.contains.put(pair, base.ID == ancestor)
	return base.ID == ancestor, nil
}

type user struct {
	Username string `json:"username"`
}

// MergeRequest is a merge request of the server.
type MergeRequest struct {
	Number        int       `json:"iid"`
	State         string    `json:"state"` // opened, merged, closed or locked
	Description   string    `json:"description"`
	SourceBranch  string    `json:"source_branch"`
	TargetBranch  string    `json:"target_branch"`
	SourceProject int       `json:"source_project_id"`
	TargetProject int       `json:"target_project_id"`
	WebURL        string    `json:"web_url"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	MergedAt      time.Time `json:"merged_at"`
	MergeUser     user      `json:"merge_user"`
	ClosedAt      time.Time `json:"closed_at"`
	ClosedBy      user      `json:"closed_by"`
	SHA           string    `json:"sha"`
	SquashSHA     string    `json:"squash_commit_sha"`
	MergeStatus   string    `json:"detailed_merge_status"`
	Author        user      `json:"author"`
	// Only in the answer for one merge request.
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

// Merges says whether it is for this branch, not one of the same name in a fork, and for main.
func (m MergeRequest) Merges(branch string) bool {
	return m.SourceBranch == branch && m.SourceProject == m.TargetProject && m.TargetBranch == mainBranch
}

// MergedSHA is the commit that main got.
func (m MergeRequest) MergedSHA() string {
	if m.SquashSHA != "" {
		return m.SquashSHA
	}
	return m.SHA
}

// MergeRequestsOf returns the server's merge requests of a branch to main, in any state.
func (p *Project) MergeRequestsOf(ctx context.Context, branch string) ([]MergeRequest, error) {
	var found, own []MergeRequest
	_, err := p.get(ctx, "/merge_requests", url.Values{
		"scope": {"all"}, "state": {"all"}, "author_username": {p.username}, "target_branch": {mainBranch},
		"source_branch": {branch}, "per_page": {"100"},
	}, &found)
	for i := range found {
		// The filters are GitLab's; what is trusted is checked here too.
		if m := &found[i]; p.Own(m) && m.Merges(branch) {
			own = append(own, *m)
		}
	}
	return own, err
}

// Own says whether the server made it, to merge into main.
func (p *Project) Own(m *MergeRequest) bool {
	return m.Author.Username == p.username && m.TargetBranch == mainBranch
}

// MergeRequests returns every merge request of the server, the oldest first. Some can turn out not
// to be Own.
func (p *Project) MergeRequests(ctx context.Context) ([]MergeRequest, error) {
	// By their creation, which does not change while the pages are read.
	return list[MergeRequest](ctx, p, "/merge_requests", url.Values{
		"scope": {"all"}, "state": {"all"}, "author_username": {p.username}, "order_by": {"created_at"}, "sort": {"asc"},
	})
}

// CommitsOf returns the commits of a merge request, which GitLab keeps when the branch is gone.
func (p *Project) CommitsOf(ctx context.Context, number int) ([]ListedCommit, error) {
	return list[ListedCommit](ctx, p, "/merge_requests/"+strconv.Itoa(number)+"/commits", url.Values{})
}

// CameWith returns the merge requests, of any account, that brought a commit to main. GitLab also
// lists those that only contain it, for example one from main into another branch.
func (p *Project) CameWith(ctx context.Context, sha string) ([]MergeRequest, error) {
	all, err := list[MergeRequest](ctx, p, "/repository/commits/"+url.PathEscape(sha)+"/merge_requests", url.Values{})
	return slices.DeleteFunc(all, func(m MergeRequest) bool {
		return m.TargetBranch != mainBranch || m.State != "merged" && m.State != "locked" // which is being merged
	}), err
}

// PageSize is the number of merge requests on a full page.
const PageSize = 100

// UpdatedMergeRequests returns a page of the server's merge requests that were updated at this
// time or later, the oldest update first. Some can turn out not to be Own.
func (p *Project) UpdatedMergeRequests(ctx context.Context, since time.Time, page int) ([]MergeRequest, error) {
	var found []MergeRequest
	_, err := p.get(ctx, "/merge_requests", url.Values{
		"scope": {"all"}, "state": {"all"}, "author_username": {p.username}, "updated_after": {since.UTC().Format(time.RFC3339Nano)},
		"order_by": {"updated_at"}, "sort": {"asc"}, "per_page": {strconv.Itoa(PageSize)}, "page": {strconv.Itoa(page)},
	}, &found)
	return found, err
}

// MergeRequest returns one merge request with its pipeline.
func (p *Project) MergeRequest(ctx context.Context, number int) (MergeRequest, error) {
	var m MergeRequest
	_, err := p.get(ctx, "/merge_requests/"+strconv.Itoa(number), nil, &m)
	return m, err
}

// Difference is what a branch adds to main.
type Difference struct {
	Commits []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"commits"`
	Files []struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
		New     bool   `json:"new_file"`
		Deleted bool   `json:"deleted_file"`
	} `json:"diffs"`
}

// Difference returns false when there is no such branch.
func (p *Project) Difference(ctx context.Context, branch string) (Difference, bool, error) {
	var d Difference
	_, err := p.get(ctx, "/repository/compare", url.Values{"from": {mainBranch}, "to": {branch}}, &d)
	if errors.Is(err, upstream.ErrNotFound) {
		return d, false, nil
	}
	return d, err == nil, err
}

// Pipeline is a pipeline of main.
type Pipeline struct {
	ID        int       `json:"id"`
	SHA       string    `json:"sha"`
	Source    string    `json:"source"` // push, schedule, or web and api when a person started it
	WebURL    string    `json:"web_url"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (p Pipeline) finished() bool {
	return slices.Contains([]string{"success", "failed", "canceled", "skipped"}, p.Status) && !p.UpdatedAt.IsZero()
}

// Pipelines returns the latest pipelines of main, the newest first.
func (p *Project) Pipelines(ctx context.Context) ([]Pipeline, error) {
	var pipelines []Pipeline
	_, err := p.get(ctx, "/pipelines", url.Values{"ref": {mainBranch}, "order_by": {"id"}, "sort": {"desc"}, "per_page": {"100"}}, &pipelines)
	return pipelines, err
}

// PushOf returns the pipeline of the push that brought a commit to main, however long ago, and false when there is
// none: the first one of those that have it.
func (p *Project) PushOf(ctx context.Context, commit string) (push Pipeline, found bool, err error) {
	made, known := p.made.get(commit)
	if !known {
		var c struct {
			Date time.Time `json:"committed_date"`
		}
		if _, err := p.get(ctx, "/repository/commits/"+url.PathEscape(commit), nil, &c); errors.Is(err, upstream.ErrNotFound) {
			return push, false, nil
		} else if err != nil {
			return push, false, err
		}
		made = c.Date
		p.made.put(commit, made)
	}
	// None is older than the commit. Between that and its merge others can have been pushed.
	query := url.Values{"ref": {mainBranch}, "source": {"push"}, "updated_after": {made.UTC().Format(time.RFC3339)}, "order_by": {"id"}, "sort": {"asc"}}
	err = pages(query, func() (http.Header, int, error) {
		var page []Pipeline
		header, err := p.get(ctx, "/pipelines", query, &page)
		for _, one := range page {
			contains, err := p.Contains(ctx, one.SHA, commit)
			if err != nil && !errors.Is(err, ErrUnknownCommit) {
				return nil, 0, err
			}
			if contains {
				push, found = one, true
				return nil, 0, nil // there is no need for another page
			}
		}
		return header, len(page), err
	})
	return push, found, err
}

// Job is the last run of a job of a pipeline.
type Job struct {
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Started  time.Time `json:"started_at"`
	Finished time.Time `json:"finished_at"`
}

// Job returns a job of a pipeline by its name, without a status when there is no such job.
// Of a job that was run again, GitLab lists the last run.
func (p *Project) Job(ctx context.Context, pipeline Pipeline, name string) (Job, error) {
	job := jobOf{pipeline.ID, pipeline.UpdatedAt.UnixNano(), name}
	if known, ok := p.jobs.get(job); ok {
		return known, nil
	}
	var found Job
	query := url.Values{}
	err := pages(query, func() (http.Header, int, error) {
		var jobs []Job
		header, err := p.get(ctx, fmt.Sprintf("/pipelines/%d/jobs", pipeline.ID), query, &jobs)
		for _, j := range jobs {
			if j.Name == name && found.Status == "" {
				found = j
			}
		}
		return header, len(jobs), err
	})
	// One that runs in a pipeline that has finished was started again since that was read.
	if err == nil && pipeline.finished() && slices.Contains([]string{"", "success", "failed", "canceled", "skipped"}, found.Status) {
		p.jobs.put(job, found)
	}
	return found, err
}

// Artifact returns a file that a job published, and false when it has none at this path.
func (p *Project) Artifact(ctx context.Context, job Job, path string) ([]byte, bool, error) {
	content, _, err := p.client.Get(ctx, fmt.Sprintf("%s/jobs/%d/artifacts/%s", p.path, job.ID, path), nil)
	if errors.Is(err, upstream.ErrNotFound) {
		return nil, false, nil
	}
	return content, err == nil, err
}

// Commit is a change of one file on a new branch.
type Commit struct {
	Branch, Message         string
	AuthorName, AuthorEmail string
	Action                  string // create, update or delete
	Path, Content           string
}

// CreateCommit makes the branch from main and its commit at once, and returns the commit's
// id. ErrInvalid means that GitLab made neither: the branch exists, or the file is not as the
// action needs it.
func (p *Project) CreateCommit(ctx context.Context, c Commit) (string, error) {
	action := map[string]string{"action": c.Action, "file_path": c.Path}
	if c.Action != "delete" {
		action["content"] = c.Content
	}
	answer, err := p.client.Post(ctx, p.path+"/repository/commits", map[string]any{
		"branch": c.Branch, "start_branch": mainBranch, "commit_message": c.Message,
		"author_name": c.AuthorName, "author_email": c.AuthorEmail,
		"actions": []any{action},
	})
	if err != nil {
		return "", err
	}
	var made struct{ ID string }
	return made.ID, upstream.Decode(p.path+"/repository/commits", answer, &made)
}

// CreateMergeRequest asks to merge a branch into main. ErrConflict means that the branch
// has an open one.
//
// GitLab looks a branch up in a list it caches, which can miss one that was just created: it
// then says for a moment that the branch does not exist. That is a refusal, so nothing was
// made and the call is repeated, for about 8 seconds.
func (p *Project) CreateMergeRequest(ctx context.Context, branch, title, description string) (MergeRequest, error) {
	var m MergeRequest
	for pause := 500 * time.Millisecond; ; pause *= 2 {
		answer, err := p.client.Post(ctx, p.path+"/merge_requests", map[string]any{
			"source_branch": branch, "target_branch": mainBranch, "title": title, "description": description,
			"remove_source_branch": true,
		})
		if err == nil {
			return m, upstream.Decode(p.path+"/merge_requests", answer, &m)
		}
		if !errors.Is(err, upstream.ErrInvalid) || pause > 4*time.Second {
			return m, err
		}
		select {
		case <-ctx.Done():
			return m, err
		case <-time.After(pause):
		}
	}
}
