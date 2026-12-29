// Package runplanetest has the test that every module of the run plane passes, and what tests need
// to use a module.
package runplanetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/upstream"
)

// Owner is as long as the id of an agent, which is what the files have as the owner.
const Owner = "agt-0123456789abcdef0123456789abcdef"

// UID is the id of a Capacity, which the files have from format 2 on.
const UID = "cap-0123456789abcdef0123456789abcdef"

// Build makes the module with clients that the test controls.
type Build func(*GitLab) runplane.Module

// Run is the conformance test: what the specification asks of a module (openspec, run-plane), for
// each kind that it names. A package of a module without it fails the tests. decided has settings that the
// module takes, for each kind that it can make in a placement.
func Run(t *testing.T, build Build, decided map[string]capacity.Settings) {
	t.Helper()
	for _, fault := range Faults(build, decided) {
		t.Error(fault)
	}
}

// Faults are all that Run finds.
func Faults(build Build, decided map[string]capacity.Settings) (faults []string) {
	fail := func(format string, args ...any) { faults = append(faults, fmt.Sprintf(format, args...)) }
	d := build(nil).Describe()
	if d.Name == "" || d.Contract == 0 || d.Engine == "" || d.Applied == "" || d.Available == "" || d.Format < 1 || len(d.Kinds)+len(d.Providers) == 0 {
		fail("the description lacks something: %+v", d)
	}
	kinds := slices.Clone(d.Kinds)
	for _, name := range slices.Sorted(maps.Keys(d.Providers)) { // what only a configuration offers has no first format
		if !slices.Contains(kinds, name) {
			kinds = append(kinds, name)
		}
	}
	for _, name := range kinds {
		if capacity.Lookup(name) == nil {
			fail("the module names %s, which is no kind", name)
			continue
		}
		for format := 1; format <= d.Format; format++ {
			if !hasFormat(d, name, format) {
				continue
			}
			as := func(m runplane.Module, kind string) Kind {
				k := Of(m, kind)
				k.UID = UID
				if k.Format = format; format > 1 {
					k.Placement = "somewhere"
					if in := d.Providers[kind]; len(in) > 0 && in[0] != "kubernetes" {
						k.Cloud = in[0]
					}
					if s, ok := decided[kind]; ok {
						k.Settings = &s
					}
				}
				return k
			}
			checkFiles(as(build(nil), name), as(build(nil), name), d, kinds, as, fail)
			checkEvidence(as, name, d.Available == "gitlab", build, fail)
		}
	}
	return faults
}

// hasFormat says whether the module has files of the kind in a format. What the code offers has the first one, and what a
// configuration offers the others.
func hasFormat(d runplane.Description, kind string, format int) bool {
	if format == 1 {
		return slices.Contains(d.Kinds, kind)
	}
	return len(d.Providers[kind]) > 0
}

// Examples has two Capacities of each kind, with the least and with the greatest it can ask for, and
// for a kind that connects two for each kind of service.
func Examples() map[string][]capacity.Parameters {
	all := map[string][]capacity.Parameters{}
	for _, k := range capacity.Kinds() {
		if k.Connects() {
			continue
		}
		least, greatest := capacity.Parameters{}, capacity.Parameters{}
		for _, d := range k.Parameters {
			switch {
			case d.Type == "integer":
				least[d.Name], greatest[d.Name] = d.Minimum, d.Maximum
			case len(d.Values) > 0:
				least[d.Name], greatest[d.Name] = d.Values[0], d.Values[len(d.Values)-1]
			case d.Name == "plan": // of a configuration
				least[d.Name], greatest[d.Name] = "p", strings.Repeat("p", d.Maximum)
			default:
				least[d.Name], greatest[d.Name] = strings.Repeat("é", d.Minimum), strings.Repeat("a (b), c.d'e_f-", d.Maximum)[:d.Maximum]
			}
		}
		all[k.Name] = []capacity.Parameters{least, greatest}
		switch k.ConnectsBy {
		case "attachment":
			all["attachment"] = append(all["attachment"],
				capacity.Parameters{"service": k.Name + ".s", "namespace": "n", "alias": "a", "rotation": 1},
				capacity.Parameters{"service": k.Name + "." + strings.Repeat("s", 40), "namespace": strings.Repeat("n", 40), "alias": strings.Repeat("a", 20), "rotation": 1000000})
		case "access":
			all["access"] = append(all["access"],
				capacity.Parameters{"service": k.Name + ".s", "namespace": "n", "service_account": "a", "role": "read-only"},
				capacity.Parameters{"service": k.Name + "." + strings.Repeat("s", 40), "namespace": strings.Repeat("n", 40), "service_account": strings.Repeat("a", 63), "role": "read-write"})
		}
	}
	return all
}

// secretField is a field that would hold a credential. The name of a field in a list, such as the
// keys of a Secret, is a reference.
var secretField = regexp.MustCompile(`(?i)"[^"]*(password|passwd|token|secret_?key|private_?key|access_?key)[^"]*"\s*:`)

// checkFiles has the module twice: what one of them remembers is not in the file.
func checkFiles(k, second Kind, d runplane.Description, kinds []string, as func(runplane.Module, string) Kind, says func(string, ...any)) {
	fail := func(format string, args ...any) {
		if d.Format > 1 {
			format += fmt.Sprintf(" (format %d)", k.Format)
		}
		says(format, args...)
	}
	long := strings.Repeat("x", 39)
	if at := k.Path("x"); at != path.Clean(at) || path.IsAbs(at) || strings.HasPrefix(at, "..") || path.Base(at) != "x.json" ||
		at != k.Module.File(k.Whole("x", Owner, Examples()[k.Name][0])) || k.Path(long+"x") == k.Path(long+"y") {
		fail("%s: the path %s is not <directory>/<name>.json, from the kind, the name, the format and the placement alone", k.Name, at)
	}
	elsewhere := k
	if elsewhere.Placement = "elsewhere"; k.Format > 1 && k.Path("x") == elsewhere.Path("x") {
		fail("%s: two placements have the path %s", k.Name, k.Path("x"))
	}
	for _, p := range Examples()[k.Name] {
		content, err := k.Render("x", Owner, p)
		again, _ := second.Render("x", Owner, p)
		if err != nil || !json.Valid(content) || string(again) != string(content) {
			fail("%s: two files of %v differ, or are no JSON (%v):\n%s", k.Name, p, err, content)
			continue
		}
		want := k.Whole("x", Owner, p)
		if k.Format == 1 { // which does not say who the Capacity is
			want.UID = ""
			if without, _ := k.Module.Render(want); string(without) != string(content) {
				fail("%s: a file of the first format says more than it did:\n%s", k.Name, content)
			}
		}
		if back, err := k.Module.Parse(k.Order("x"), content); err != nil || !reflect.DeepEqual(back, want) {
			fail("%s: the file of %+v is read as %+v, %v", k.Name, want, back, err)
		}
		// Where another format has its files, this one is that format, or it is none there.
		for other := 1; other <= d.Format; other++ {
			if !hasFormat(d, k.Name, other) {
				continue
			}
			at := k.Order("x")
			at.Format = other
			found, err := k.Module.Parse(at, content)
			if same := k.Module.File(at) == k.Path("x"); same && (err != nil || found.Format != k.Format) || !same && err == nil {
				fail("%s: its file, where format %d has its own, is read as format %d, %v", k.Name, other, found.Format, err)
			}
		}
		connection, err := json.Marshal(k.Connection("x", p))
		if err != nil || secretField.Match(content) || secretField.Match(connection) {
			fail("%s: the file or the connection has a field for a credential (%v): %s", k.Name, err, connection)
		}
		if !agrees(k.Connection("x", p), k.Kind, k.Cloud, p) {
			fail("%s: its connection is not what the table of kinds says of it: %s", k.Name, connection)
		}

		added, changed := altered(content)
		for at, file := range changed {
			if back, err := k.Module.Parse(k.Order("x"), file); err == nil && reflect.DeepEqual(back, want) {
				fail("%s: a file with another %s was read as if nothing had changed", k.Name, at)
			}
		}
		foreign := map[string][]byte{"nothing": nil, "a list": []byte("[]"), "an empty object": []byte("{}"), "text after it": append(slices.Clone(content), "{}"...)}
		foreign["no valid owner"] = bytes.ReplaceAll(content, []byte(Owner), []byte("Alice B"))
		for at, file := range added {
			foreign["a field added to "+at] = file
		}
		for _, sibling := range kinds {
			if other := capacity.Lookup(sibling); other != nil && sibling != k.Name && hasFormat(d, sibling, k.Format) {
				foreign["what a "+sibling+" has"], _ = as(k.Module, sibling).Render("x", Owner, Examples()[sibling][0])
			}
		}
		for what, file := range foreign {
			owner, back, err := k.Parse("x", file)
			if err == nil {
				fail("%s: a file with %s was read", k.Name, what)
			} else if owner != "" || back != nil {
				fail("%s: a file with %s was refused, and read as %s %v", k.Name, what, owner, back)
			}
		}
		if _, _, err := k.Parse("y", content); err == nil && bytes.Contains(content, []byte(k.ResourceName("x"))) {
			fail("%s: the file of x was read as that of y", k.Name)
		}
	}
	_ = k.Connection("x", nil) // before anything is known of it
}

// agrees says whether a connection has the interface and the attributes, or the keys, that the table of kinds
// promises to agents.
func agrees(c *runplane.Connection, k *capacity.Kind, provider string, p capacity.Parameters) bool {
	if k == capacity.Attachment {
		id, _ := p["service"].(string)
		service, _ := capacity.ParseID(id)
		return c != nil && c.Secret != nil && c.Attributes == nil && c.Interface == service.Interface && slices.Equal(c.Secret.Keys, service.SecretKeys)
	}
	says := k.On(provider)
	if c == nil || says.Interface == "" {
		return c == nil && says.Interface == ""
	}
	for _, value := range c.Attributes {
		if _, whole := value.(int); !whole && (reflect.TypeOf(value) != reflect.TypeFor[string]() || value == "") {
			return false
		}
	}
	return c.Interface == says.Interface && c.Secret == nil && slices.Equal(slices.Sorted(maps.Keys(c.Attributes)), slices.Sorted(slices.Values(says.Attributes)))
}

// altered gives the same content with a field more, once for each object in it, and with another
// value, once for each value.
func altered(content []byte) (added, changed map[string][]byte) {
	added, changed = map[string][]byte{}, map[string][]byte{}
	var whole any
	_ = json.Unmarshal(content, &whole)
	var walk func(at string, v any, set func(any))
	walk = func(at string, v any, set func(any)) {
		other := v
		switch v := v.(type) {
		case map[string]any:
			v["added"] = "by hand"
			added[at], _ = json.Marshal(whole)
			delete(v, "added")
			for name, inner := range v {
				walk(at+"."+name, inner, func(other any) { v[name] = other })
			}
			return
		case []any:
			for i, inner := range v {
				walk(fmt.Sprintf("%s[%d]", at, i), inner, func(other any) { v[i] = other })
			}
			return
		case string:
			other = v + "x"
		case float64:
			other = v + 1
		case bool:
			other = !v
		}
		set(other)
		changed[at], _ = json.Marshal(whole)
		set(v)
	}
	walk("$", whole, nil)
	return added, changed
}

const planted = "planted-credential"

// checkEvidence takes from a module that names GitLab as the source of its resources that it asks no cluster: it knows
// what its engine published, and the GitLab of this test has nothing.
func checkEvidence(as func(runplane.Module, string) Kind, kind string, published bool, build Build, fail func(string, ...any)) {
	look := runplane.Look{
		Order:  as(nil, kind).Whole("x", Owner, Examples()[kind][0]),
		OnMain: true, Accepted: strings.Repeat("a", 40), Log: slog.New(slog.DiscardHandler),
	}
	released := look
	released.OnMain = false
	observe := func(l runplane.Look, g *GitLab, o *Objects) (runplane.Evidence, capacity.Status, error) {
		e, err := build(g).Observe(context.Background(), In(o, l))
		action := capacity.Create
		if !l.OnMain {
			action = capacity.Release
		}
		if e.Execution == capacity.Executed && e.Run == nil || e.Run != nil && (e.Run.ID == "" || e.Run.Revision == "") {
			fail("%s: the execution %s has the run %+v", kind, e.Execution, e.Run)
		}
		if e.At.After(time.Now()) { // it would never get old
			fail("%s: the evidence is of %s, which is to come", kind, e.At)
		}
		status, _ := capacity.Decide(capacity.Facts{
			OnMain: l.OnMain, Action: action, State: capacity.Merged, Execution: e.Execution, ExecutionMessage: e.Message, Resources: e.Resources,
		})
		return e, status, err
	}

	// An engine or a cluster that is silent is asked once, and is unknown: never the end of a Capacity.
	for _, l := range []runplane.Look{look, released} {
		o := &Objects{Err: upstream.ErrUnavailable}
		e, status, err := observe(l, &GitLab{}, o)
		if published && len(o.Asked) == 0 {
			if err != nil || status.Phase == capacity.Ready || status.Phase == capacity.Released {
				fail("%s: without any evidence, on main %v: %+v, %v", kind, l.OnMain, status, err)
			}
			continue
		}
		if err != nil || len(o.Asked) > 1 || status.Phase != capacity.Unknown || status.Conditions[2].Status != "Unknown" {
			fail("%s: with a cluster that is silent, on main %v: %d calls, %+v, %v", kind, l.OnMain, len(o.Asked), status, err)
		}
		if e.Resources == nil {
			fail("%s: with a cluster that is silent it has no resource, which would be the end of a Capacity", kind)
		}
	}
	for _, l := range []runplane.Look{look, released} {
		refusing := &Objects{Err: upstream.ErrRefused}
		if _, status, err := observe(l, &GitLab{}, refusing); err != nil || status.Phase != capacity.Unknown && (!published || len(refusing.Asked) > 0) {
			fail("%s: refused by the cluster, on main %v: %+v, %v", kind, l.OnMain, status, err)
		}
		// Without GitLab there is no evidence: the former observation stays.
		silent := &GitLab{Err: upstream.ErrUnavailable}
		if _, _, err := observe(l, silent, &Objects{Answer: compared(l.Accepted)}); silent.Asked > 0 && !errors.Is(err, upstream.ErrUnavailable) || silent.Asked > 1 {
			fail("%s: with a GitLab that is silent, on main %v: %d calls, %v", kind, l.OnMain, silent.Asked, err)
		}
	}
	// A file on main that nobody can read has no owner and no parameters.
	func() {
		defer func() {
			if p := recover(); p != nil {
				fail("%s: with a file that cannot be read: panic: %v", kind, p)
			}
		}()
		l := look
		l.Owner, l.Parameters, l.Settings = "", nil, nil
		if _, status, err := observe(l, &GitLab{}, &Objects{Answer: compared(l.Accepted)}); err != nil || status.Phase == capacity.Ready {
			fail("%s: with a file that cannot be read: %+v, %v", kind, status, err)
		}
	}()
	// After a release, what is absent is said to be absent.
	empty := &Objects{}
	e, _, err := observe(released, &GitLab{}, empty)
	if err != nil {
		fail("%s: after a release: %v", kind, err)
	}
	for _, r := range e.Resources {
		if r.State != capacity.Absent && (!published || len(empty.Asked) > 0) {
			fail("%s: after a release %s %s is %s", kind, r.Kind, r.Name, r.State)
		}
	}
	// What an object holds is not repeated, and no Secret is read.
	for _, l := range []runplane.Look{look, released} {
		o := &Objects{Answer: compared(look.Accepted)}
		e, _, err := observe(l, &GitLab{}, o)
		if said := fmt.Sprintf("%+v %+v %v", e, e.Run, err); strings.Contains(said, planted) {
			fail("%s: the evidence repeats a credential: %s", kind, said)
		}
		for _, at := range o.Asked {
			if strings.Contains(at, "/secrets") {
				fail("%s: a Secret was read: %s", kind, at)
			}
		}
	}
}

// In is the question with this cluster to read.
func In(o runplane.Objects, l runplane.Look) runplane.Look {
	l.Cluster = o
	return l
}

// compared is an object that holds a credential wherever an object can, and that Argo CD compared
// with this commit.
func compared(commit string) string {
	return fmt.Sprintf(`{
		"metadata": {"annotations": {"password": %[1]q}, "labels": {"password": %[1]q}},
		"data": {"password": %[1]q}, "stringData": {"password": %[1]q},
		"spec": {"forProvider": {"password": %[1]q}, "source": {"helm": {"valuesObject": {"password": %[1]q}}}},
		"status": {"atProvider": {"password": %[1]q}, "sync": {"revision": %[2]q}}
	}`, planted, commit)
}

// GitLab answers a module: it has every commit, and one pipeline that applied main. With an Err it
// fails.
type GitLab struct {
	Err   error
	Asked int
}

// Contains says yes.
func (g *GitLab) Contains(context.Context, string, string) (bool, error) {
	g.Asked++
	return g.Err == nil, g.Err
}

// Pipelines has one.
func (g *GitLab) Pipelines(context.Context) ([]gitlab.Pipeline, error) {
	g.Asked++
	return []gitlab.Pipeline{{ID: 1, SHA: strings.Repeat("a", 40)}}, g.Err
}

// Job ended well.
func (g *GitLab) Job(context.Context, gitlab.Pipeline, string) (gitlab.Job, error) {
	g.Asked++
	return gitlab.Job{Status: "success"}, g.Err
}

// PushOf is that of the one pipeline.
func (g *GitLab) PushOf(ctx context.Context, _ string) (gitlab.Pipeline, bool, error) {
	all, err := g.Pipelines(ctx)
	return all[0], err == nil, err
}

// Artifact is none.
func (g *GitLab) Artifact(context.Context, gitlab.Job, string) ([]byte, bool, error) {
	g.Asked++
	return nil, false, g.Err
}

// Objects answers a module with the same Answer for every path, and says that there is none without
// one. With an Err it fails.
type Objects struct {
	Answer string
	Err    error
	Asked  []string // the paths
}

// Get answers.
func (o *Objects) Get(_ context.Context, at string, into any) (bool, error) {
	if o.Asked = append(o.Asked, at); o.Err != nil || o.Answer == "" {
		return false, o.Err
	}
	return true, json.Unmarshal([]byte(o.Answer), into)
}
