package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/store"
)

// Import brings what the registry has to its state in GitLab and adds what it lacks, or only says
// what it would do. admin is an administrator's: the server's role has no right to it. named says
// which agent, by id, a name in a record without an id means.
func Import(ctx context.Context, c *Config, project *gitlab.Project, modules *runplane.Registry, admin *pgxpool.Pool, named map[string]string, apply bool) (*store.Taken, error) {
	s := &Server{config: c, gitlab: project, modules: modules}
	// Everything is read before the transaction, which would hold up the servers, and which
	// PostgreSQL ends when it waits.
	t, left, err := s.takeover(ctx, admin)
	if err != nil {
		return nil, err
	}
	t.Named = named
	// What the merge requests do not explain is known once they are recorded, so first in vain.
	taken, err := store.Import(ctx, admin, *t, false)
	if err != nil {
		return nil, err
	}
	t.Looked = taken.Unexplained
	for _, id := range slices.Sorted(maps.Keys(t.Looked)) {
		if t.Files[id], err = s.behind(ctx, id, t.Ways[id], t.Owners[id], t.UIDs[id]); err != nil {
			return nil, err
		}
		if t.Files[id] == nil {
			left = append(left, fmt.Sprintf("%s is on main, and no commit there that the server made names the same agent as the file: nobody gets it until the file has the id of the agent whose request was the last", id))
		}
	}
	if taken, err = store.Import(ctx, admin, *t, apply); err != nil {
		return nil, err
	}
	taken.Left = append(left, taken.Left...)
	return taken, nil
}

var branchID = regexp.MustCompile(`/(req-[0-9a-f]{32})$`)

// takeover reads the requests of the registry, then the merge requests, then the names of the
// files on main. left has what cannot be trusted.
func (s *Server) takeover(ctx context.Context, admin *pgxpool.Pool) (t *store.Takeover, left []string, err error) {
	project := int64(s.config.GitLab.ProjectID)
	t = &store.Takeover{ProjectID: project, Since: time.Now(), Files: map[string]*store.Past{}, Ways: map[string]capacity.Way{}, Owners: map[string]string{}, UIDs: map[string]string{}, Placements: s.modules.Placements}
	requests, err := store.AllRequests(ctx, admin)
	if err != nil {
		return nil, nil, err
	}
	byID, byBranch := map[string]*store.Request{}, map[string]*store.Request{}
	for i := range requests {
		r := &requests[i]
		byID[r.ID] = r
		if r.ProjectID == project {
			byBranch[r.Branch] = r // the last, as for the follower
		}
	}

	all, err := s.gitlab.MergeRequests(ctx)
	if err != nil {
		return nil, nil, err
	}
	ofBranch := map[string][]gitlab.MergeRequest{}
	var latest time.Time
	for _, m := range all {
		if m.UpdatedAt.After(latest) {
			latest = m.UpdatedAt
		}
		if s.gitlab.Own(&m) {
			ofBranch[m.SourceBranch] = append(ofBranch[m.SourceBranch], m)
		} else {
			left = append(left, fmt.Sprintf("merge request %d is not one of the server into main", m.Number))
		}
	}
	// In GitLab's time, as the place of the follower. Without any merge request, this machine's has to do.
	if latest.IsZero() {
		latest = t.Since.Add(-time.Hour)
	}
	if latest.Before(t.Since) {
		t.Since = latest
	}
	t.Since = t.Since.Add(-followOverlap)

	seen := map[string]bool{}
	for _, branch := range slices.SortedFunc(maps.Keys(ofBranch), func(a, b string) int {
		x, y := &ofBranch[a][0], &ofBranch[b][0]
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.Number, y.Number))
	}) {
		m := theOne(ofBranch[branch])
		record, ok := capacity.ParseDescription(m.Description)
		r := byBranch[branch]
		if id := branchID.FindStringSubmatch(branch); r == nil && id != nil {
			r = byID[id[1]]
		} else if r == nil && ok {
			r = byID[record.ID()]
		}
		if r != nil && r.Branch == branch {
			seen[r.ID] = true
			t.Known = append(t.Known, store.Known{RequestID: r.ID, Status: r.Status, MergeRequest: s.decision(m)})
			continue
		}
		// The branch too: whoever may edit a description can copy one.
		if !ok || !record.IsOfBranch(branch) {
			left = append(left, fmt.Sprintf("merge request %d: its description has no record of a request for its branch", m.Number))
			continue
		}
		if way := (capacity.Way{Module: record.Module, Format: record.Format, Placement: record.Placement}); record.Module != "" && (!s.modules.Reads(way) || !s.modules.Makes(capacity.Lookup(record.Kind), way)) {
			left = append(left, fmt.Sprintf("merge request %d: %s has format %d of the module %s in the placement %s, which this program and its configuration do not have for this kind: it is not imported",
				m.Number, record.Capacity, way.Format, way.Module, way.Placement))
			continue
		}
		commit, err := s.commitWith(ctx, m.Number, record)
		if err != nil {
			return nil, nil, err
		}
		if commit == "" {
			left = append(left, fmt.Sprintf("merge request %d: its description does not have the record of its commit: one of them was altered", m.Number))
			continue
		}
		t.Unknown = append(t.Unknown, store.Past{Record: record, MergeRequest: s.decision(m), CommitSHA: commit})
	}
	for i := range requests {
		r := &requests[i]
		if seen[r.ID] || r.Status != store.Queued && r.Status != store.Submitted {
			continue
		}
		if capacity.Lookup(r.Kind) == nil {
			left = append(left, fmt.Sprintf("request %s: %v", r.ID, errUnknownKind(r.Kind)))
			continue
		}
		d, err := s.unlisted(ctx, r)
		if err != nil {
			return nil, nil, err
		}
		t.Known = append(t.Known, store.Known{RequestID: r.ID, Status: r.Status, MergeRequest: d})
	}
	// As the follower meets them.
	slices.SortStableFunc(t.Known, func(a, b store.Known) int { return a.UpdatedAt.Compare(b.UpdatedAt) })

	looked := map[string]bool{}
	for _, k := range capacity.Kinds() {
		for _, directory := range s.modules.Directories(k) {
			looked[directory.Path] = true
			module := s.modules.Named(directory.Module)
			files, err := s.gitlab.Files(ctx, directory.Path)
			if err != nil {
				return nil, nil, err
			}
			for _, file := range files {
				name, isJSON := strings.CutSuffix(file, ".json")
				if !isJSON || !capacity.ValidName(name) {
					continue
				}
				id := capacity.ID(k.Name, name)
				at := s.modules.Order(k, name, directory.Way)
				content, there, err := s.gitlab.File(ctx, module.File(at))
				if err != nil {
					return nil, nil, err
				}
				if !there { // any more
					continue
				}
				if _, twice := t.Files[id]; twice {
					left = append(left, fmt.Sprintf("%s: main has two files of it, and %s is not looked at. Remove one, then import again", id, module.File(at)))
					continue
				}
				t.Files[id] = nil
				found, err := module.Parse(at, content)
				if err != nil {
					left = append(left, fmt.Sprintf("%s: its file on main cannot be read, so nobody can use it: %v. Correct it, then import again", id, err))
				} else {
					at.Format = found.Format
				}
				t.Ways[id] = capacity.Way{Module: directory.Module, Format: at.Format, Placement: directory.Placement}
				t.Owners[id], t.UIDs[id] = found.Owner, found.UID
			}
		}
	}
	placed, err := s.gitlab.Tree(ctx, runplane.Root)
	if err != nil {
		return nil, nil, err
	}
	for _, file := range placed {
		if !looked[path.Dir(file)] && strings.HasSuffix(file, ".json") {
			left = append(left, file+" is on main, for a module, a placement or a kind that this program and its configuration do not have: it is not imported")
		}
	}
	return t, append(left, sameUID(t, requests)...), nil
}

// sameUID takes out of an import the Capacities that claim the id of another one, and says which. One that
// the registry has keeps it.
func sameUID(t *store.Takeover, requests []store.Request) (left []string) {
	claims := map[string][]string{}
	claim := func(uid, id, owner string) {
		if who := id + " of " + owner; uid != "" && !slices.Contains(claims[uid], who) {
			claims[uid] = append(claims[uid], who)
		}
	}
	for _, r := range requests {
		claim(r.CapacityUID, capacity.ID(r.Kind, r.Name), r.AgentID)
	}
	for _, p := range t.Unknown {
		claim(p.UID, p.Capacity, p.AgentID)
	}
	for id, uid := range t.UIDs {
		claim(uid, id, t.Owners[id])
	}
	t.Unknown = slices.DeleteFunc(t.Unknown, func(p store.Past) bool { return len(claims[p.UID]) > 1 })
	for id, uid := range t.UIDs {
		if len(claims[uid]) > 1 {
			delete(t.Files, id)
		}
	}
	for _, uid := range slices.Sorted(maps.Keys(claims)) {
		if who := claims[uid]; len(who) > 1 {
			slices.Sort(who)
			left = append(left, fmt.Sprintf("%s have one id, %s: neither is imported. Remove the file, or close the merge request, that has it wrongly, then import again", strings.Join(who, " and "), uid))
		}
	}
	return left
}

// commitWith returns the commit of a merge request that has this record, or "" when another one
// has a different record too.
func (s *Server) commitWith(ctx context.Context, number int, record capacity.Record) (string, error) {
	commits, err := s.gitlab.CommitsOf(ctx, number)
	found := ""
	for _, c := range commits {
		r, ok := capacity.ParseCommitMessage(c.Message)
		if ok && !r.Same(record) {
			return "", err
		}
		if ok {
			found = c.ID
		}
	}
	return found, err
}

// behind returns the request that brought the file of a Capacity to main, or nil: that of the last
// commit with a record. One that came with somebody else's merge request does not count: its
// author chose the message. One that came with the server's counts when nothing there says that it
// was put on the branch later; else nobody knows whose the file is. The owner that the file names, if
// it does, must be that of the record, and so must the id of the Capacity.
func (s *Server) behind(ctx context.Context, id string, way capacity.Way, owner, uid string) (*store.Past, error) {
	k, name := capacity.ParseID(id)
	commits, err := s.gitlab.FileCommits(ctx, s.modules.Named(way.Module).File(s.modules.Order(k, name, way)))
	if err != nil {
		return nil, err
	}
	for _, c := range commits {
		record, ok := capacity.ParseCommitMessage(c.Message)
		if !ok || record.Capacity != id {
			continue
		}
		all, err := s.gitlab.CameWith(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		if own := slices.IndexFunc(all, func(m gitlab.MergeRequest) bool { return s.gitlab.Own(&m) }); own >= 0 {
			if ok, err := s.vouches(ctx, &all[own], record, owner); !ok {
				return nil, err
			}
		} else if len(all) > 0 {
			continue
		}
		// A file from before the registry has a name, which another agent can have by now: it never agrees
		// with a record that has an id.
		if owner != "" && owner != cmp.Or(record.AgentID, record.Agent) || uid != record.UID {
			return nil, nil
		}
		p := &store.Past{Record: record, CommitSHA: c.ID, MergeRequest: store.MergeRequest{
			State: capacity.Merged, SubmittedAt: c.CommittedAt, DecidedAt: c.CommittedAt, MergedSHA: c.ID,
		}}
		if record.RequestID == "" {
			return p, nil
		}
		p.Branch = "a2p/" + record.Kind + "/" + record.Name + "/" + record.RequestID
		// There can be one, when its description was altered.
		m, err := s.mergeRequestOf(ctx, p.Branch)
		if m != nil {
			p.Number, p.URL, p.SubmittedAt, p.UpdatedAt = m.Number, s.reachable(m.WebURL), m.CreatedAt, m.UpdatedAt
			if stateOf(m) == capacity.Merged {
				p.DecidedBy = m.MergeUser.Username
			}
		}
		return p, err
	}
	return nil, nil
}

// vouches says whether a merge request of the server is the one of a record that one of its commits
// has. Who may push to the branch can put another commit there, and who may edit the description can
// change that: the owner in the file on main, which was merged, decides between the two.
func (s *Server) vouches(ctx context.Context, m *gitlab.MergeRequest, record capacity.Record, owner string) (bool, error) {
	if commit, err := s.commitWith(ctx, m.Number, record); commit == "" || err != nil || !record.IsOfBranch(m.SourceBranch) {
		return false, err
	}
	described, ok := capacity.ParseDescription(m.Description)
	return ok && described.Same(record) || owner != "", nil // behind compared it
}
