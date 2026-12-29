package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
	"github.com/chussenot/a2p/internal/runplane/crossplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// requests are the files of this program for git, of every provider and placement.
const requests = ":(glob)" + runplane.Root + "/terraform*/**"

// repository is the clone of the project of requests that a job has, with its whole history.
type repository struct{ dir string }

func (r repository) git(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	var out, trouble bytes.Buffer
	c := exec.CommandContext(ctx, "git", append([]string{"-C", r.dir}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = strings.NewReader(stdin), &out, &trouble
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(trouble.String()))
	}
	return out.Bytes(), nil
}

// main is the newest commit of main, by its full name: a tag can be called main too.
func (r repository) main(ctx context.Context) (string, error) {
	if _, err := r.git(ctx, "", "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/main:refs/a2p/main"); err != nil {
		return "", err
	}
	commit, err := r.git(ctx, "", "rev-parse", "--verify", "refs/a2p/main^{commit}")
	return strings.TrimSpace(string(commit)), err
}

// changed are the paths below a directory that differ between two commits.
func (r repository) changed(ctx context.Context, before, after, dir string) ([]string, error) {
	out, err := r.git(ctx, "", "diff", "--name-only", "--no-renames", "-z", before, after, "--", dir)
	return split(out), err
}

// split takes the names that git ends with a zero.
func split(out []byte) (names []string) {
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// contents are those of blobs, by their ids. Never by a path: git reads one request from each line, and a name can have two.
func (r repository) contents(ctx context.Context, blobs []string) (map[string][]byte, error) {
	found := map[string][]byte{}
	if len(blobs) == 0 {
		return found, nil
	}
	out, err := r.git(ctx, strings.Join(blobs, "\n")+"\n", "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	answer := bufio.NewReader(bytes.NewReader(out))
	for _, blob := range blobs {
		head, err := answer.ReadString('\n')
		size, ok := strings.CutPrefix(strings.TrimSuffix(head, "\n"), blob+" blob ")
		length, bad := strconv.Atoi(size)
		if err != nil || !ok || bad != nil {
			return nil, fmt.Errorf("git cat-file says %q of %s", head, blob)
		}
		content := make([]byte, length+1) // with the end of the line that follows
		if _, err := io.ReadFull(answer, content); err != nil {
			return nil, err
		}
		found[blob] = content[:length]
	}
	return found, nil
}

// regular says whether git's mode is that of a file. A symbolic link or another repository has no content here.
func regular(mode string) bool { return mode == "100644" || mode == "100755" }

// uidOf is the id that a file of the module terraform states, and empty for another one.
func uidOf(content []byte) string {
	var f struct {
		UID string `json:"uid"`
	}
	_ = json.Unmarshal(content, &f)
	return f.UID
}

// change is what one step of main did to a file.
type change struct {
	path          string
	before, after version
}

// version is what was in a file, nil where there was none, and the id that it states.
type version struct {
	content []byte
	uid     string
}

func versionOf(content []byte) version { return version{content, uidOf(content)} }

// changes reads what git says with --raw -z: ":<mode> <mode> <blob before> <blob after> <status>", then the path.
func (r repository) changes(ctx context.Context, args ...string) ([]change, error) {
	out, err := r.git(ctx, "", args...)
	if err != nil {
		return nil, err
	}
	fields := split(out)
	var sides [][2]string // the mode and the blob, before and after in turn
	var blobs []string
	for i := 0; i+1 < len(fields); i += 2 {
		said := strings.Fields(fields[i])
		if len(said) != 5 {
			return nil, fmt.Errorf("git %s says %q", args[0], fields[i])
		}
		for _, side := range [][2]string{{strings.TrimPrefix(said[0], ":"), said[2]}, {said[1], said[3]}} {
			sides = append(sides, side)
			if regular(side[0]) {
				blobs = append(blobs, side[1])
			}
		}
	}
	slices.Sort(blobs)
	contents, err := r.contents(ctx, slices.Compact(blobs))
	if err != nil {
		return nil, err
	}
	at := func(side [2]string) version {
		switch {
		case side[0] == "000000":
			return version{}
		case regular(side[0]):
			return versionOf(contents[side[1]])
		}
		return version{content: []byte{}}
	}
	var all []change
	for i := 0; i < len(sides); i += 2 {
		all = append(all, change{fields[i+1], at(sides[i]), at(sides[i+1])})
	}
	return all, nil
}

// history is every change of the files for this program, the newest first. Only the first parents count: what
// happened inside a merged branch was never on main. So GitLab must merge with a commit of its own, not by moving main
// through the commits of a branch (scripts/gitlab.sh).
func (r repository) history(ctx context.Context, tip string) ([]change, error) {
	return r.changes(ctx, "log", "--first-parent", "--diff-merges=first-parent", "--no-renames", "--raw", "--no-abbrev", "--format=", "-z", tip, "--", requests)
}

// entry is a file of the desired state, of whichever engine.
type entry struct {
	path    string
	blob    string // empty for what is no regular file, which has no content
	content []byte
	kind    *capacity.Kind
	name    string
	uid     string // that of the Capacity, empty in format 1
	owner   string
	named   []capacity.Reference
}

// tree is every file of requests at one commit.
type tree struct {
	commit  string
	entries []entry
}

// modules are those whose files can name a Capacity. They read here and ask nobody.
var modules = func() *runplane.Registry {
	r, err := runplane.NewRegistry(capacity.Kinds(), nil, nil, argocd.New(nil, nil), crossplane.New(nil, nil), crossplane.NewAWS(nil, nil), crossplane.NewGCP(nil, nil), terraform.New(nil, nil))
	if err != nil {
		panic(err) // the same for every start: a test finds it
	}
	return r
}()

// tree reads the files of requests at a commit.
func (r repository) tree(ctx context.Context, commit string) (tree, error) {
	kinds := map[string]*capacity.Kind{} // by the directory of format 1
	below := []string{runplane.Root + "/"}
	for _, k := range capacity.Kinds() {
		if k.Declared { // it has no format 1
			continue
		}
		dir := path.Dir(modules.For(k.Name).File(modules.Order(k, "x", capacity.Way{Format: 1, Placement: capacity.Local})))
		kinds[dir] = k
		below = append(below, dir+"/")
	}
	t := tree{commit: commit}
	out, err := r.git(ctx, "", append([]string{"ls-tree", "-r", "-z", commit, "--"}, below...)...)
	if err != nil {
		return t, err
	}
	var blobs []string
	for _, line := range split(out) {
		said, file, _ := strings.Cut(line, "\t") // "<mode> <type> <id>"
		if path.Ext(file) != ".json" {
			continue
		}
		blob := strings.Fields(said)
		e := entry{path: file, name: strings.TrimSuffix(path.Base(file), ".json"), kind: kinds[path.Dir(file)]}
		if parts := strings.Split(file, "/"); parts[0] == runplane.Root && len(parts) == 5 {
			e.kind = capacity.Lookup(parts[3])
		}
		if regular(blob[0]) {
			e.blob = blob[2]
			blobs = append(blobs, e.blob)
		}
		t.entries = append(t.entries, e)
	}
	contents, err := r.contents(ctx, blobs)
	if err != nil {
		return t, err
	}
	for i := range t.entries {
		e := &t.entries[i]
		if e.content = contents[e.blob]; e.kind != nil {
			e.read()
		}
	}
	return t, nil
}

// read asks the module of the file for its Capacity. One that nobody understands names nothing.
func (e *entry) read() {
	way := capacity.Way{Module: modules.Describe(e.kind.Name).Name, Format: 1, Placement: capacity.Local}
	if parts := strings.Split(e.path, "/"); parts[0] == runplane.Root {
		way = capacity.Way{Module: parts[1], Format: 2, Placement: parts[2]}
	}
	var o runplane.Order
	switch m := modules.Named(way.Module); {
	case way.Format == 2 && terraform.IsModule(way.Module):
		request, _ := terraform.ReadRequest(terraform.Directory(way.Module, way.Placement), e.path, e.content)
		o.UID, o.Owner, o.Parameters = request.UID, request.Owner, request.Parameters
	case m != nil:
		o, _ = m.Parse(modules.Order(e.kind, e.name, way), e.content)
	}
	e.uid, e.owner, e.named = o.UID, o.Owner, e.kind.References(o.Parameters)
}

// with is the file that has the id, and nil when there is none. That another one is for the same is an error.
func (t tree) with(uid string) (*entry, error) {
	for i := range t.entries {
		if e := &t.entries[i]; e.uid == uid {
			return e, t.twice([]string{e.path})
		}
	}
	return nil, nil
}

// twice says which of these files have the id, or the kind and name, of another file.
func (t tree) twice(paths []string) (faults error) {
	uids, names := map[string]string{}, map[string]string{}
	for _, e := range t.entries {
		for _, said := range []struct {
			id   string
			seen map[string]string
		}{{e.uid, uids}, {id(e), names}} {
			other := said.seen[said.id]
			if said.id != "" && other != "" && (slices.Contains(paths, e.path) || slices.Contains(paths, other)) {
				faults = errors.Join(faults, fmt.Errorf("%s and %s are both for %s", other, e.path, said.id))
			}
			said.seen[said.id] = e.path
		}
	}
	return faults
}

// foreign says which files of the other engines, among these, a2p did not write. An engine can apply more than this program
// reads: Argo CD takes every manifest below its directory, whatever its name is.
func (t tree) foreign(ctx context.Context, r repository, commit string, paths []string) (faults, err error) {
	out, err := r.git(ctx, "", "ls-tree", "-r", "-z", "--name-only", commit, "--", runplane.Root+"/")
	if err != nil {
		return nil, err
	}
	for _, file := range split(out) {
		if !slices.Contains(paths, file) || path.Base(file) == "README.md" || terraform.IsModule(strings.Split(file, "/")[1]) ||
			slices.ContainsFunc(t.entries, func(e entry) bool { return e.path == file && e.uid != "" }) {
			continue
		}
		faults = errors.Join(faults, fmt.Errorf("%s is not a file that a2p writes, and its engine could apply it", file))
	}
	return faults, nil
}

func id(e entry) string {
	if e.kind == nil {
		return ""
	}
	return capacity.ID(e.kind.Name, e.name)
}

// owns refuses a file that names what does not belong to its owner. a2p looks at that when it accepts a request. A merge
// request that somebody else made, or opened again, comes to main without it.
func (t tree) owns(r terraform.Request, directory string) error {
	for _, named := range capacity.Lookup(r.Kind).References(r.Parameters) {
		found := false
		for _, e := range t.entries {
			if e.kind == nil || e.kind != named.Kind || e.name != named.Name {
				continue
			}
			found = true
			if e.owner != r.Owner || named.Parameter == "service" && (e.uid != r.ServiceUID || !strings.HasPrefix(e.path, directory)) {
				return fmt.Errorf("%s names as its %s %s, which is not the one of its owner in this placement: nothing is granted", capacity.ID(r.Kind, r.Name), named.Parameter, id(e))
			}
		}
		if !found {
			return fmt.Errorf("%s names a %s that is not on main: nothing is granted", capacity.ID(r.Kind, r.Name), named.Parameter)
		}
	}
	return nil
}

// user is a file that needs the Capacity: one with its id in it, wherever that is, or one that names it.
func (t tree) user(uid, kind, name string) string {
	for _, e := range t.entries {
		if strings.HasPrefix(e.path, runplane.Root+"/") && bytes.Contains(e.content, []byte(uid)) {
			return e.path
		}
		for _, r := range e.named {
			if r.Kind != nil && r.Kind.Name == kind && r.Name == name {
				return e.path
			}
		}
	}
	return ""
}
