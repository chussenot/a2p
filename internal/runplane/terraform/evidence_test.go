package terraform

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

const accepted = 10 // the number of the accepted commit: those from this one on have it behind them

func sha(n int) string { return fmt.Sprintf("%040d", n) }

// at is a time, in minutes after nine.
func at(minute int) time.Time { return time.Date(2026, 12, 28, 9, minute, 0, 0, time.UTC) }

// ran is a pipeline with its only job.
type ran struct {
	source string
	commit int
	job    string // its name, by default "apply local"
	status string
	from   int // in minutes, as the end
	to     int
	says   string // the document of the Capacity
}

// pipelines is GitLab with these, the oldest first. The first push with a commit is the one that brought it.
type pipelines struct {
	all   []ran
	calls int
}

func (g *pipelines) one(i int) gitlab.Pipeline {
	status := g.all[i].status
	if status == "pending" {
		status = "running"
	}
	return gitlab.Pipeline{ID: i + 1, SHA: sha(g.all[i].commit), Source: g.all[i].source, Status: status, WebURL: fmt.Sprintf("https://gitlab.example/%d", i+1)}
}

func (g *pipelines) Contains(_ context.Context, commit, ancestor string) (bool, error) {
	if commit == sha(0) {
		return false, gitlab.ErrUnknownCommit
	}
	return commit >= ancestor, nil
}

func (g *pipelines) Pipelines(context.Context) (list []gitlab.Pipeline, err error) {
	g.calls++
	for i := range g.all {
		list = append([]gitlab.Pipeline{g.one(i)}, list...)
	}
	return list, nil
}

func (g *pipelines) PushOf(_ context.Context, commit string) (gitlab.Pipeline, bool, error) {
	g.calls++
	for i, p := range g.all {
		if p.source == "push" && sha(p.commit) >= commit {
			return g.one(i), true, nil
		}
	}
	return gitlab.Pipeline{}, false, nil
}

func (g *pipelines) Job(_ context.Context, p gitlab.Pipeline, name string) (gitlab.Job, error) {
	g.calls++
	r := g.all[p.ID-1]
	if r.job == "" {
		r.job = "apply local"
	}
	if name != r.job {
		return gitlab.Job{}, nil
	}
	j := gitlab.Job{ID: p.ID, Status: r.status, Started: at(r.from)}
	if r.to > 0 {
		j.Finished = at(r.to)
	}
	return j, nil
}

func (g *pipelines) Artifact(_ context.Context, j gitlab.Job, path string) ([]byte, bool, error) {
	g.calls++
	says := g.all[j.ID-1].says
	return []byte(says), says != "" && path == "evidence/"+runplanetest.UID+".json", nil
}

// says is a document from these minutes, with the state of its two resources and what else a test changes.
func says(from, to, revision int, outcome, namespace, quota string, change ...func(*Document)) string {
	d := Document{
		Schema: 1, UID: runplanetest.UID, Capacity: "namespace.x", Module: "terraform", Placement: capacity.Local, Revision: sha(revision), Action: "apply",
		Outcome: outcome, BeganAt: at(from), EndedAt: at(to), Resources: []DocumentResource{{Type: "kubernetes_namespace_v1", Name: "this"}, {Type: "kubernetes_resource_quota_v1", Name: "this"}},
	}
	for i, state := range []string{namespace, quota} {
		if d.Resources[i].State = capacity.ResourceState(state); state != "absent" {
			d.Resources[i].Health = "working"
		}
	}
	if outcome == "failed" {
		d.Message = "exceeded quota"
	}
	for _, f := range change {
		f(&d)
	}
	content, _ := json.Marshal(d)
	return string(content)
}

func over(d *Document) { d.Ended = true }

// The table of the design, row by row.
func TestExecution(t *testing.T) {
	const matching, different, absent = "matching", "different", "absent"
	done := says(1, 2, 10, "succeeded", matching, matching)
	failed := says(1, 2, 10, "failed", matching, absent)
	push := func(status, document string) ran {
		return ran{source: "push", commit: 10, status: status, from: 1, to: 3, says: document}
	}
	waits := ran{source: "push", commit: 10, status: "pending"}
	runs := ran{source: "push", commit: 10, status: "running", from: 1}
	look := func(job string, commit, from int, document string) ran {
		return ran{source: "schedule", commit: commit, job: job + " local", status: "success", from: from, to: from + 2, says: document}
	}
	for name, tt := range map[string]struct {
		released bool
		all      []ran
		want     string // the execution, the pipeline, the revision and the message
	}{
		"no pipeline":                        {want: "awaiting_execution, No pipeline has started to apply it."},
		"none has the commit":                {all: []ran{{source: "push", commit: 9, status: "success", says: done}}, want: "awaiting_execution, No pipeline has started to apply it."},
		"its push had nothing for Terraform": {all: []ran{{source: "push", commit: 10, status: "success", job: "other"}}, want: "awaiting_execution, No pipeline has started to apply it."},
		"it waits":                           {all: []ran{waits}, want: "awaiting_execution 1 10 The job of pipeline 1 is pending."},
		"it runs":                            {all: []ran{runs}, want: "executing 1 10 The job of pipeline 1 is running."},
		"it succeeded":                       {all: []ran{push("success", done)}, want: "executed 1 10 Pipeline 1 applied it."},
		"it succeeded, and another failed":   {all: []ran{push("failed", done)}, want: "executed 1 10 Pipeline 1 applied it."},
		"it read a newer main":               {all: []ran{push("success", says(1, 2, 12, "succeeded", matching, matching))}, want: "executed 1 12 Pipeline 1 applied it."},
		"it failed":                          {all: []ran{push("failed", failed)}, want: "execution_failed 1 10 Pipeline 1 did not apply it: exceeded quota"},
		"killed":                             {all: []ran{push("failed", "")}, want: "execution_failed 1 10 The job of pipeline 1 is failed, and nobody can tell from it what became of this."},
		"canceled":                           {all: []ran{push("canceled", "")}, want: "execution_canceled 1 10 The job of pipeline 1 is canceled, and nobody can tell from it what became of this."},
		"succeeded without a document":       {all: []ran{push("success", "")}, want: "execution_unknown 1 10 The job of pipeline 1 is success, and nobody can tell from it what became of this."},

		"another schema":                       {all: []ran{push("failed", strings.Replace(done, `"schema":1`, `"schema":2`, 1))}, want: "execution_unknown 1 10 The job of pipeline 1 is failed, and nobody can tell from it what became of this."},
		"of another Capacity":                  {all: []ran{push("success", strings.Replace(done, `"namespace.x"`, `"namespace.y"`, 1))}, want: "execution_unknown 1 10 "},
		"with another uid":                     {all: []ran{push("success", strings.Replace(done, "cap-0", "cap-1", 1))}, want: "execution_unknown 1 10 "},
		"of another placement":                 {all: []ran{push("success", strings.Replace(done, `"local"`, `"local-b"`, 1))}, want: "execution_unknown 1 10 "},
		"too large":                            {all: []ran{push("success", done+strings.Repeat(" ", MaxDocument))}, want: "execution_unknown 1 10 "},
		"of a main from before":                {all: []ran{push("success", says(1, 2, 9, "succeeded", matching, matching))}, want: "execution_unknown 1 10 "},
		"of a main that is lost":               {all: []ran{push("success", says(1, 2, 0, "succeeded", matching, matching))}, want: "execution_unknown 1 10 "},
		"of the end, for a file that is there": {all: []ran{push("success", says(1, 2, 10, "succeeded", absent, absent, over))}, want: "execution_unknown 1 10 "},

		"started again by a person":        {all: []ran{push("failed", failed), {source: "web", commit: 11, status: "success", from: 5, to: 6, says: says(5, 6, 11, "succeeded", matching, matching)}}, want: "executed 2 11 Pipeline 2 applied it."},
		"by the API":                       {all: []ran{push("failed", failed), {source: "api", commit: 11, status: "success", from: 5, to: 6, says: says(5, 6, 11, "succeeded", matching, matching)}}, want: "executed 2 11 "},
		"that one runs":                    {all: []ran{push("failed", failed), {source: "web", commit: 11, status: "running", from: 5}}, want: "executing 2 11 The job of pipeline 2 is running."},
		"that one waits":                   {all: []ran{push("failed", failed), {source: "web", commit: 11, status: "pending"}}, want: "awaiting_execution 2 11 "},
		"that one waits, the first runs":   {all: []ran{runs, {source: "web", commit: 11, status: "pending"}}, want: "executing 1 10 "},
		"that one was canceled":            {all: []ran{push("failed", failed), {source: "web", commit: 11, status: "canceled"}}, want: "execution_failed 1 10 Pipeline 1 did not apply it: exceeded quota"},
		"that one runs, the first is done": {all: []ran{push("success", done), {source: "web", commit: 11, status: "running", from: 5}}, want: "executed 1 10 "},
		"that one failed for it":           {all: []ran{push("success", done), {source: "web", commit: 11, status: "failed", from: 5, to: 6, says: says(5, 6, 11, "failed", absent, absent)}}, want: "execution_failed 2 11 "},
		"a person, before the commit":      {all: []ran{{source: "web", commit: 9, status: "running", from: 1}, waits}, want: "awaiting_execution 2 10 "},
		"a person, a main that is lost":    {all: []ran{{source: "web", commit: 0, status: "running", from: 1}, waits}, want: "awaiting_execution 2 10 "},

		"failed, a later look finds all":             {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching))}, want: "executed 2 11 Pipeline 2 found it as main says."},
		"killed, a later look finds all":             {all: []ran{push("failed", ""), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching))}, want: "executed 2 11 "},
		"never seen, a look finds all":               {all: []ran{look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching))}, want: "executed 1 11 "},
		"failed, a later look finds a difference":    {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "succeeded", different, matching))}, want: "execution_failed 1 10 "},
		"failed, a later look failed":                {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "failed", matching, matching))}, want: "execution_failed 1 10 "},
		"failed, a look finds nothing to look at":    {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching, func(d *Document) { d.Resources = []DocumentResource{} }))}, want: "execution_failed 1 10 "},
		"a look beside it finds all":                 {all: []ran{push("failed", failed), look("refresh", 11, 2, says(2, 6, 11, "succeeded", matching, matching))}, want: "execution_failed 1 10 "},
		"a look finds all, another apply runs":       {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching)), {source: "web", commit: 11, status: "running", from: 8}}, want: "executing 3 11 "},
		"succeeded, a later look finds a difference": {all: []ran{push("success", done), look("refresh", 11, 5, says(5, 6, 11, "succeeded", different, matching))}, want: "executed 1 10 "},
		"the last look has not ended":                {all: []ran{push("failed", failed), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching)), {source: "schedule", commit: 11, job: "refresh local", status: "running", from: 8}}, want: "executed 2 11 "},

		"released":                             {released: true, all: []ran{push("success", says(1, 2, 10, "succeeded", absent, absent, over))}, want: "executed 1 10 Pipeline 1 applied it."},
		"released, and it does not say so":     {released: true, all: []ran{push("success", says(1, 2, 10, "succeeded", absent, absent))}, want: "execution_unknown 1 10 "},
		"release refused":                      {released: true, all: []ran{push("failed", failed)}, want: "execution_failed 1 10 Pipeline 1 did not apply it: exceeded quota"},
		"refused again":                        {released: true, all: []ran{push("failed", failed), look("finish", 11, 5, says(5, 6, 11, "failed", different, absent, func(d *Document) { d.Message = "still in use" }))}, want: "execution_failed 2 11 Pipeline 2 did not apply it: still in use"},
		"refused, ended by the schedule":       {released: true, all: []ran{push("failed", failed), look("finish", 11, 5, says(5, 6, 11, "succeeded", absent, absent, over))}, want: "executed 2 11 "},
		"killed, ended by the schedule":        {released: true, all: []ran{push("failed", ""), look("finish", 11, 5, says(5, 6, 11, "succeeded", absent, absent, over))}, want: "executed 2 11 "},
		"ended, whatever failed later":         {released: true, all: []ran{push("success", says(1, 2, 10, "succeeded", absent, absent, over)), {source: "web", commit: 11, status: "failed", from: 5, to: 6, says: says(5, 6, 11, "failed", absent, absent)}}, want: "executed 1 10 "},
		"canceled, the schedule was before it": {released: true, all: []ran{look("finish", 9, 0, ""), push("canceled", "")}, want: "execution_canceled 2 10 "},
		"only a look":                          {released: true, all: []ran{push("canceled", ""), look("refresh", 11, 5, says(5, 6, 11, "succeeded", matching, matching))}, want: "execution_canceled 1 10 "},
	} {
		t.Run(name, func(t *testing.T) {
			g := &pipelines{all: tt.all}
			l := lookAt(!tt.released)
			e, err := New(g).Observe(t.Context(), runplanetest.In(&runplanetest.Objects{}, l))
			got := string(e.Execution)
			if e.Run != nil {
				got += " " + e.Run.ID + " " + strings.TrimLeft(e.Run.Revision, "0") + " " + e.Message
			} else {
				got += ", " + e.Message
			}
			if err != nil || !strings.HasPrefix(got, tt.want) || !strings.HasSuffix(tt.want, " ") && got != tt.want {
				t.Errorf("%q, %v, want %q", got, err, tt.want)
			}
			if !e.At.IsZero() || len(e.Resources) != 3 {
				t.Errorf("the resources are read live: %+v", e)
			}
			if g.calls > 8 {
				t.Errorf("%d calls", g.calls)
			}
		})
	}
}

// lookAt is a question about the namespace x of format 2, whose last commit is the accepted one.
func lookAt(onMain bool) runplane.Look {
	return runplane.Look{
		Order: runplane.Order{
			Kind: capacity.Lookup("namespace"), Name: "x", UID: runplanetest.UID, Format: 2, Owner: runplanetest.Owner,
			Placement:  capacity.Placement{Name: capacity.Local, Provider: "kubernetes"},
			Parameters: capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5},
			Settings:   &capacity.Settings{Offering: capacity.Parameters{"root_module": 1}},
		},
		OnMain: onMain, Accepted: sha(accepted), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// What a run says of itself, and what it says when the message of its document names the place.
func TestRunOfAnExecution(t *testing.T) {
	g := &pipelines{all: []ran{{source: "push", commit: 10, status: "failed", from: 1, to: 3, says: says(1, 2, 11, "failed", "matching", "absent")}}}
	e, err := New(g).Observe(t.Context(), runplanetest.In(&runplanetest.Objects{}, lookAt(true)))
	if want := (runplane.Run{ID: "1", URL: "https://gitlab.example/1", Revision: sha(11), Began: at(1), Ended: at(3)}); err != nil || e.Run == nil || *e.Run != want {
		t.Errorf("the run is %+v, %v, want %+v", e.Run, err, want)
	}
	const instead = "the owner has its message."
	for message, want := range map[string]string{
		"exceeded quota":                     "exceeded quota",
		"no identity for eu-aws":             instead,
		"arn:aws:sts::123456789012:x failed": instead,
		"":                                   instead,
		"could not delete non-empty bucket due to error when listing contents: 123456789012": "could not delete non-empty bucket. The owner has its message.",
	} {
		l := lookAt(true)
		l.Placement = capacity.Placement{Name: "eu-aws", Provider: "aws", Account: "123456789012", Region: "eu-west-3"}
		got := said{document: &Document{Message: message}}.withoutPlace(l)
		if got != want {
			t.Errorf("%q is told as %q", message, got)
		}
	}
}

// The resources are read live whatever the document says, and the namespace must have the id of the Capacity.
func TestLiveResources(t *testing.T) {
	done := &pipelines{all: []ran{{source: "push", commit: 10, status: "success", from: 1, to: 3, says: says(1, 2, 10, "succeeded", "matching", "matching")}}}
	object := func(uid, pods string) string {
		return fmt.Sprintf(`{"metadata": {"labels": {"app.kubernetes.io/managed-by": "terraform"}, "annotations": {"a2p.chussenot.github.io/owner": %q, "a2p.chussenot.github.io/uid": %q}},
			"spec": {"hard": {"requests.cpu": "500m", "requests.memory": "512Mi", "limits.memory": "512Mi", "pods": %q}}, "status": {"phase": "Active"}}`, runplanetest.Owner, uid, pods)
	}
	for name, tt := range map[string]struct {
		object string
		format int
		want   string
	}{
		"as main says":         {object(runplanetest.UID, "5"), 2, "matching matching matching"},
		"quota edited by hand": {object(runplanetest.UID, "9"), 2, "matching different matching"},
		"of another Capacity":  {object("cap-00000000000000000000000000000000", "5"), 2, "different matching matching"},
		"of the first format":  {object("", "5"), 1, "matching matching matching"},
	} {
		l := lookAt(true)
		l.Format = tt.format
		e, err := New(done).Observe(t.Context(), runplanetest.In(&runplanetest.Objects{Answer: tt.object}, l))
		var states []string
		for _, r := range e.Resources {
			states = append(states, string(r.State))
		}
		if got := strings.Join(states, " "); err != nil || got != tt.want {
			t.Errorf("%s: %s, %v, want %s", name, got, err, tt.want)
		}
	}
	// Nobody knows whose file was once at this path: only what exists counts.
	l := lookAt(false)
	l.UID = ""
	if e, err := New(done).Observe(t.Context(), runplanetest.In(&runplanetest.Objects{}, l)); err != nil || e.Execution != "" || len(e.Resources) != 3 {
		t.Errorf("without an id: %+v, %v", e, err)
	}
}

func TestOffering(t *testing.T) {
	m := New(nil)
	for name, tt := range map[string]struct {
		settings capacity.Parameters
		place    capacity.Placement
		want     string
	}{
		"right":           {capacity.Parameters{"root_module": 1}, capacity.Placement{Name: "local-b"}, ""},
		"no version":      {nil, capacity.Placement{Name: "local-b"}, "root_module"},
		"version 0":       {capacity.Parameters{"root_module": 0}, capacity.Placement{Name: "local-b"}, "root_module"},
		"a text":          {capacity.Parameters{"root_module": "1"}, capacity.Placement{Name: "local-b"}, "root_module"},
		"another setting": {capacity.Parameters{"root_module": 1, "cpu": 1}, capacity.Placement{Name: "local-b"}, "no setting cpu"},
		"a member of the place": {capacity.Parameters{"root_module": 1}, capacity.Placement{Name: "local-b", Modules: map[string]jsontext.Value{"terraform": jsontext.Value(`{}`)}},
			"the member terraform of the placement local-b"},
	} {
		var faults []string
		for _, err := range m.CheckOffering(capacity.Offering{Kind: "namespace", Settings: tt.settings}, []capacity.Placement{tt.place}) {
			faults = append(faults, err.Error())
		}
		if got := strings.Join(faults, "\n"); tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
