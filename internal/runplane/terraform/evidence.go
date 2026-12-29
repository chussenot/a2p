package terraform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
)

// said is what a job of a2p-terraform said of one Capacity.
type said struct {
	gitlab.Pipeline
	job      gitlab.Job // without a status when the pipeline has no such job
	document *Document  // nil without one that counts
	unclear  bool       // there is one, and nothing can be concluded from it
}

// ask reads what a job says of the Capacity, once it has ended.
func (m module) ask(ctx context.Context, l runplane.Look, p gitlab.Pipeline, command string) (s said, err error) {
	s.Pipeline = p
	if s.job, err = m.gitlab.Job(ctx, p, command+" "+l.Placement.Name); err != nil || !slices.Contains([]string{"success", "failed", "canceled"}, s.job.Status) {
		return s, err
	}
	content, found, err := m.gitlab.Artifact(ctx, s.job, "evidence/"+l.UID+".json")
	if err != nil || !found {
		return s, err
	}
	d, fault := ReadDocument(content)
	if fault == nil {
		fault = d.about(l, m.name)
	}
	if fault != nil {
		l.Log.Warn("nothing can be concluded from the document of a job", "capacity", capacity.ID(l.Kind.Name, l.Name), "uid", l.UID, "pipeline", p.ID, "error", fault.Error())
		s.unclear = true
		return s, nil
	}
	contains, err := m.gitlab.Contains(ctx, d.Revision, l.Accepted)
	if errors.Is(err, gitlab.ErrUnknownCommit) {
		return s, nil
	}
	if contains { // else it is from before
		s.document = &d
	}
	return s, err
}

// about says why a document is not one of this Capacity, or not one of what main says now.
func (d Document) about(l runplane.Look, module string) error {
	if d.UID != l.UID || d.Capacity != capacity.ID(l.Kind.Name, l.Name) || d.Module != module || d.Placement != l.Placement.Name {
		return fmt.Errorf("it is about %s by %s in %s, with the uid %s", d.Capacity, d.Module, d.Placement, d.UID)
	}
	if d.Outcome == "succeeded" && d.Ended == l.OnMain {
		return fmt.Errorf("it says that the end of the Capacity is %v, and that of its file is %v", d.Ended, !l.OnMain)
	}
	return nil
}

// ended is when the job did the last thing for the Capacity.
func (s said) ended() time.Time {
	if s.document != nil {
		return s.document.EndedAt
	}
	return s.job.Finished
}

func (s said) evidence(e capacity.Execution, message string) runplane.Evidence {
	run := &runplane.Run{ID: strconv.Itoa(s.ID), URL: s.WebURL, Revision: s.SHA, Began: s.job.Started, Ended: s.job.Finished}
	if s.document != nil {
		run.Revision = s.document.Revision
	}
	return runplane.Evidence{Execution: e, Message: message, Run: run}
}

// published says whether the accepted commit was carried out, by what the jobs published (ADR-0020). Three
// pipelines can have the newest word on it: that of the push which has the commit, the last one that a person
// started since, and the last scheduled one that ended. found is the newest document, which says what exists, and nil
// when none counts. A caller who reads that live needs no scheduled look once an apply succeeded.
func (m module) published(ctx context.Context, l runplane.Look, live bool) (e runplane.Evidence, found *Document, err error) {
	var none runplane.Evidence
	var applies []said
	apply := func(p gitlab.Pipeline) error {
		s, err := m.ask(ctx, l, p, "apply")
		if s.job.Status != "" {
			applies = append(applies, s)
		}
		return err
	}
	push, pushed, err := m.gitlab.PushOf(ctx, l.Accepted)
	if err == nil && pushed {
		err = apply(push)
	}
	if err != nil {
		return none, nil, err
	}
	// shortcut: one page. With more than a hundred pipelines a day, ask for those of each source.
	latest, err := m.gitlab.Pipelines(ctx)
	if err != nil {
		return none, nil, err
	}
	if i := slices.IndexFunc(latest, func(p gitlab.Pipeline) bool { return p.Source == "web" || p.Source == "api" }); i >= 0 {
		contains, err := m.gitlab.Contains(ctx, latest[i].SHA, l.Accepted)
		if err == nil && contains {
			err = apply(latest[i])
		}
		if err != nil && !errors.Is(err, gitlab.ErrUnknownCommit) {
			return none, nil, err
		}
	}
	last := newest(applies)
	done := last != nil && last.document.Outcome == "succeeded" // a release only when it has ended
	if last != nil {
		found = last.document
	}
	applied := func() (runplane.Evidence, *Document, error) {
		return last.evidence(capacity.Executed, fmt.Sprintf("Pipeline %d applied it.", last.ID)), found, nil
	}
	if done && (live || !l.OnMain) {
		return applied()
	}

	if i := slices.IndexFunc(latest, func(p gitlab.Pipeline) bool {
		return p.Source == "schedule" && (p.Status == "success" || p.Status == "failed")
	}); i >= 0 {
		command := "refresh"
		if !l.OnMain {
			command = "finish"
		}
		s, err := m.ask(ctx, l, latest[i], command)
		switch d := s.document; {
		case err != nil:
			return none, nil, err
		case d == nil: // it looked before the commit was there, or not at all
		case d.Ended:
			return s.evidence(capacity.Executed, fmt.Sprintf("Pipeline %d applied it.", s.ID)), d, nil
		case !l.OnMain:
			applies = append(applies, s)
			last = newest(applies)
			found = last.document
		case d.Outcome == "succeeded" && !slices.ContainsFunc(applies, func(a said) bool { return a.ended().IsZero() || !d.BeganAt.After(a.ended()) }): // else it saw half of the work
			if found = d; !done && d.matches() {
				return s.evidence(capacity.Executed, fmt.Sprintf("Pipeline %d found it as main says.", s.ID)), d, nil
			}
		}
	}
	if done {
		return applied()
	}

	for _, state := range []capacity.Execution{capacity.Executing, capacity.Awaiting} {
		for _, a := range slices.Backward(applies) {
			if a.document == nil && a.execution() == state {
				return a.evidence(state, fmt.Sprintf("The job of pipeline %d is %s.", a.ID, a.job.Status)), found, nil
			}
		}
	}
	if last != nil {
		return last.evidence(capacity.NotExecuted, fmt.Sprintf("Pipeline %d did not apply it: %s", last.ID, last.withoutPlace(l))), found, nil
	}
	if len(applies) == 0 {
		return runplane.Evidence{Execution: capacity.Awaiting, Message: "No pipeline has started to apply it."}, found, nil
	}
	job, execution := applies[len(applies)-1], capacity.NotKnown
	if !slices.ContainsFunc(applies, func(a said) bool { return a.unclear }) {
		execution = job.execution()
	}
	return job.evidence(execution, fmt.Sprintf("The job of pipeline %d is %s, and nobody can tell from it what became of this.", job.ID, job.job.Status)), found, nil
}

// execution is what follows of the job alone. That it succeeded says nothing of a Capacity that it does not name.
func (s said) execution() capacity.Execution {
	switch s.job.Status {
	case "running", "canceling":
		return capacity.Executing
	case "success":
		return capacity.NotKnown
	case "failed":
		return capacity.NotExecuted
	case "canceled", "skipped":
		return capacity.Canceled
	}
	return capacity.Awaiting
}

// newest is the last word on the Capacity, and nil when no document says anything. What has ended stays so.
func newest(all []said) (last *said) {
	for i := range all {
		switch s := &all[i]; {
		case s.document == nil:
		case s.document.Ended:
			return s
		case last == nil || s.document.EndedAt.After(last.document.EndedAt):
			last = s
		}
	}
	return last
}

// matches says whether everything was as main says when the job looked.
func (d Document) matches() bool {
	return d.Outcome == "succeeded" && len(d.Resources) > 0 && !slices.ContainsFunc(d.Resources, func(r DocumentResource) bool { return r.State != capacity.Matching })
}

// withoutPlace is the message of the document, unless it says where the Capacity is: that is for the log.
func (s said) withoutPlace(l runplane.Look) string {
	message, p := s.document.Message, l.Placement
	if message != "" && (p.Name == capacity.Local || !strings.Contains(message, p.Name) && (p.Account == "" || !strings.Contains(message, p.Account))) {
		return message
	}
	l.Log.Warn("terraform", "capacity", capacity.ID(l.Kind.Name, l.Name), "pipeline", s.ID, "message", message)
	return "the owner has its message."
}
