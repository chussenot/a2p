// Package gitlab has the few calls the server makes to GitLab. Two of them write: one
// commit on a new branch, and one merge request.
package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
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
}

// New returns the project with this id. username is the server's own account: merge
// requests of other authors are never read.
func New(address string, projectID int, username, tokenFile string) *Project {
	return &Project{
		client: upstream.Client{
			URL: address, TokenFile: tokenFile, Header: "PRIVATE-TOKEN",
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

// Files returns the names of the files of a directory of main. A directory that does not
// exist has none.
func (p *Project) Files(ctx context.Context, directory string) ([]string, error) {
	var names []string
	query := url.Values{"path": {directory}, "ref": {mainBranch}}
	err := pages(query, func() (http.Header, int, error) {
		var entries []struct{ Name, Type string }
		header, err := p.get(ctx, "/repository/tree", query, &entries)
		for _, e := range entries {
			if e.Type == "blob" {
				names = append(names, e.Name)
			}
		}
		return header, len(entries), err
	})
	if errors.Is(err, upstream.ErrNotFound) {
		return nil, nil
	}
	return names, err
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

// LastCommit returns the last commit of main that git lists for a file, or "".
func (p *Project) LastCommit(ctx context.Context, path string) (string, error) {
	var commits []struct{ ID string }
	_, err := p.get(ctx, "/repository/commits", url.Values{"ref_name": {mainBranch}, "path": {path}, "per_page": {"1"}}, &commits)
	if err != nil || len(commits) == 0 {
		return "", err
	}
	return commits[0].ID, nil
}

// ErrUnknownCommit means that GitLab does not have the commit.
var ErrUnknownCommit = errors.New("GitLab does not have this commit")

// Contains says whether ancestor is commit or one of its ancestors.
func (p *Project) Contains(ctx context.Context, commit, ancestor string) (bool, error) {
	if commit == ancestor {
		return true, nil
	}
	var base struct{ ID string }
	_, err := p.get(ctx, "/repository/merge_base", url.Values{"refs[]": {commit, ancestor}}, &base)
	switch {
	case errors.Is(err, upstream.ErrInvalid):
		return false, ErrUnknownCommit
	case errors.Is(err, upstream.ErrNotFound): // no common ancestor
		return false, nil
	}
	return err == nil && base.ID == ancestor, err
}

// MergeRequest is a merge request of the server.
type MergeRequest struct {
	Number       int       `json:"iid"`
	State        string    `json:"state"` // opened, merged, closed or locked
	Description  string    `json:"description"`
	SourceBranch string    `json:"source_branch"`
	TargetBranch string    `json:"target_branch"`
	WebURL       string    `json:"web_url"`
	CreatedAt    time.Time `json:"created_at"`
	MergedAt     time.Time `json:"merged_at"`
	SHA          string    `json:"sha"`
	SquashSHA    string    `json:"squash_commit_sha"`
	MergeStatus  string    `json:"detailed_merge_status"`
	Author       struct {
		Username string `json:"username"`
	} `json:"author"`
	// Only in the answer for one merge request.
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

// MergedSHA is the commit that main got.
func (m MergeRequest) MergedSHA() string {
	if m.SquashSHA != "" {
		return m.SquashSHA
	}
	return m.SHA
}

// MergeRequests returns the server's merge requests to main, the newest first. state is
// opened or all; search, when not empty, is a word of their description.
func (p *Project) MergeRequests(ctx context.Context, state, search string) ([]MergeRequest, error) {
	var all []MergeRequest
	query := url.Values{
		"scope": {"all"}, "state": {state}, "author_username": {p.username}, "target_branch": {mainBranch},
		"order_by": {"created_at"}, "sort": {"desc"},
	}
	if search != "" {
		query.Set("search", search)
		query.Set("in", "description")
	}
	err := pages(query, func() (http.Header, int, error) {
		var page []MergeRequest
		header, err := p.get(ctx, "/merge_requests", query, &page)
		for _, m := range page {
			// The filters are GitLab's; what is trusted is checked here too.
			if m.Author.Username == p.username && m.TargetBranch == mainBranch {
				all = append(all, m)
			}
		}
		return header, len(page), err
	})
	return all, err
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
	ID     int    `json:"id"`
	SHA    string `json:"sha"`
	WebURL string `json:"web_url"`
}

// Pipelines returns the latest pipelines of main, the newest first.
func (p *Project) Pipelines(ctx context.Context) ([]Pipeline, error) {
	var pipelines []Pipeline
	_, err := p.get(ctx, "/pipelines", url.Values{"ref": {mainBranch}, "order_by": {"id"}, "sort": {"desc"}, "per_page": {"100"}}, &pipelines)
	return pipelines, err
}

// JobStatus returns the status of a job of a pipeline by its name, or "" without such a job.
// Of a job that was run again, GitLab lists the last run.
func (p *Project) JobStatus(ctx context.Context, pipeline int, name string) (string, error) {
	status := ""
	query := url.Values{}
	err := pages(query, func() (http.Header, int, error) {
		var jobs []struct{ Name, Status string }
		header, err := p.get(ctx, fmt.Sprintf("/pipelines/%d/jobs", pipeline), query, &jobs)
		for _, j := range jobs {
			if j.Name == name && status == "" {
				status = j.Status
			}
		}
		return header, len(jobs), err
	})
	return status, err
}

// Commit is a change of one file on a new branch.
type Commit struct {
	Branch, Message         string
	AuthorName, AuthorEmail string
	Action                  string // create, update or delete
	Path, Content           string
}

// CreateCommit makes the branch from main and its commit at once. ErrInvalid means that
// GitLab made neither: the branch exists, or the file is not as the action needs it.
func (p *Project) CreateCommit(ctx context.Context, c Commit) error {
	action := map[string]string{"action": c.Action, "file_path": c.Path}
	if c.Action != "delete" {
		action["content"] = c.Content
	}
	_, err := p.client.Post(ctx, p.path+"/repository/commits", map[string]any{
		"branch": c.Branch, "start_branch": mainBranch, "commit_message": c.Message,
		"author_name": c.AuthorName, "author_email": c.AuthorEmail,
		"actions": []any{action},
	})
	return err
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
