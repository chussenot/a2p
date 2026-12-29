package argocd

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
)

// parentApplication is what the module looks at in the Application that holds a directory of files.
type parentApplication struct {
	Status struct {
		Sync struct {
			Revision string `json:"revision"`
		} `json:"sync"`
		Conditions     []applicationCondition `json:"conditions"`
		Resources      []syncedResource       `json:"resources"`
		OperationState struct {
			Phase      string    `json:"phase"`
			Message    string    `json:"message"`
			StartedAt  time.Time `json:"startedAt"`
			FinishedAt time.Time `json:"finishedAt"`
			Operation  struct {
				Sync struct {
					Revision string `json:"revision"`
				} `json:"sync"`
			} `json:"operation"`
			SyncResult struct {
				Revision  string           `json:"revision"`
				Resources []syncedResource `json:"resources"`
			} `json:"syncResult"`
		} `json:"operationState"`
		History []struct { // the operations that succeeded, the oldest first
			Revision        string    `json:"revision"`
			DeployStartedAt time.Time `json:"deployStartedAt"`
			DeployedAt      time.Time `json:"deployedAt"`
		} `json:"history"`
	} `json:"status"`
}

type applicationCondition struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type syncedResource struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

// withoutPlace keeps from an agent where its Capacity is. Argo CD's own words can name the placement, or the project,
// the repository or the revision that it has: they are for the log then.
func withoutPlace(s *runplane.Sight, message string) string {
	if s.Format == 1 || message == "" {
		return message
	}
	p, err := placeOf(s.Settings)
	if err != nil && s.Settings != nil { // that of another module, whose placement says more: it looks for the rest itself
		err = json.Unmarshal(s.Settings.Placement, &p)
	}
	if err == nil && !slices.ContainsFunc([][2]string{
		{s.Placement.Name, capacity.Local}, {p.Project, ofTheCode.Project}, {p.Repository, ""}, {p.Revision, ofTheCode.Revision},
	}, func(of [2]string) bool { return of[0] != of[1] && strings.Contains(message, of[0]) }) {
		return message
	}
	s.Log.Warn("argocd", "application", s.ResourceName(), "message", message)
	return "Argo CD could not install what is on main. The owner has its message."
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func applicationPath(name string) string {
	return "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/" + name
}

// Delivered adds to the evidence the execution of a kind that Argo CD applies from GitLab's main, with
// the Application that holds what agents requested, its parent. The file of the Capacity is an
// object of this kind and namespace, with the name of the Capacity's resources. The Capacity's own entry comes first:
// the operation is the whole Application's, and the next one can be for somebody else.
//
// The table is in the design of add-capacity-crossplane, first match first.
func Delivered(ctx context.Context, s *runplane.Sight, commits runplane.Commits, parent, kind, namespace string) (runplane.Evidence, error) {
	const unknown = "Argo CD does not say whether it applied it."
	application := "Application " + parent
	if s.Format > 1 { // an agent does not see where its Capacity is
		application = "Application for it"
	}
	var app parentApplication
	switch ok, err := s.Get(ctx, applicationPath(parent), &app); {
	case err != nil:
		s.Log.Warn("kubernetes", "error", err.Error())
		return runplane.Evidence{Execution: capacity.NotKnown, Message: "Argo CD's " + application + " could not be read."}, nil
	case !ok:
		s.Log.Warn("argocd", "missing", parent)
		return runplane.Evidence{Execution: capacity.NotKnown, Message: "Argo CD has no " + application + "."}, nil
	}
	operation := app.Status.OperationState
	// Argo CD's own words can name another agent's Capacity: they are for the log.
	var run *runplane.Run
	failed := func(own, theirs string) (runplane.Evidence, error) {
		if own == "" {
			s.Log.Warn("argocd", "application", parent, "message", theirs)
			own = "Argo CD could not apply what is on main. The owner has its message."
		}
		return runplane.Evidence{Execution: capacity.NotExecuted, Message: own, Run: run}, nil
	}
	for _, c := range app.Status.Conditions {
		if c.Type == "ComparisonError" || c.Type == "InvalidSpecError" { // the second is for a project that does not allow it
			return failed("", c.Message)
		}
	}
	contains := func(revision string) (contained, known bool, err error) {
		if !commitPattern.MatchString(revision) { // Argo CD can also say HEAD, which GitLab resolves to its own
			return false, false, nil
		}
		contained, err = commits.Contains(ctx, revision, s.Accepted)
		if errors.Is(err, gitlab.ErrUnknownCommit) {
			return false, false, nil
		}
		return contained, err == nil, err
	}
	compared, known, err := contains(app.Status.Sync.Revision)
	switch {
	case err != nil:
		return runplane.Evidence{}, err
	case !known:
		return runplane.Evidence{Execution: capacity.NotKnown, Message: unknown}, nil
	case !compared:
		return runplane.Evidence{Execution: capacity.Awaiting, Message: "Merged. Argo CD has not read it from GitLab yet: it looks every 30 seconds."}, nil
	}
	revision, covered := operation.SyncResult.Revision, true
	if revision == "" {
		revision = operation.Operation.Sync.Revision
	}
	if revision != app.Status.Sync.Revision {
		if covered, _, err = contains(revision); err != nil {
			return runplane.Evidence{}, err
		}
	}
	// An operation has no id of its own, and there is none for a commit that changed nothing.
	run = &runplane.Run{ID: app.Status.Sync.Revision, Revision: app.Status.Sync.Revision}
	runOf := func(revision string, began, ended time.Time) *runplane.Run {
		return &runplane.Run{ID: revision + " " + began.UTC().Format(time.RFC3339), Revision: revision, Began: began, Ended: ended}
	}
	if covered && !operation.StartedAt.IsZero() {
		if run = runOf(revision, operation.StartedAt, operation.FinishedAt); operation.Phase == "Running" {
			run.Ended = time.Time{} // it is the end of an attempt, and the operation tries again
		}
	}
	applied := runplane.Evidence{Execution: capacity.Executed, Message: "Argo CD applied it.", Run: run}
	name := s.ResourceName()
	own := func(entries []syncedResource) *syncedResource {
		i := slices.IndexFunc(entries, func(e syncedResource) bool {
			return e.Kind == kind && e.Name == name && e.Namespace == namespace
		})
		if i < 0 {
			return nil
		}
		return &entries[i]
	}
	entry := own(app.Status.Resources)
	if entry == nil && !s.OnMain || entry != nil && s.OnMain && entry.Status == "Synced" {
		if n := len(app.Status.History); covered && operation.Phase != "Succeeded" && n > 0 { // the operation is of others, an earlier one did it
			last := app.Status.History[n-1]
			did, _, err := contains(last.Revision)
			if err != nil {
				return runplane.Evidence{}, err
			}
			if did {
				applied.Run = runOf(last.Revision, last.DeployStartedAt, last.DeployedAt)
			}
		}
		return applied, nil
	}
	if covered {
		result := own(operation.SyncResult.Resources)
		switch {
		case result != nil && result.Status == "SyncFailed":
			return failed(withoutPlace(s, result.Message), operation.Message)
		case operation.Phase == "Succeeded":
			return applied, nil
		case operation.Phase == "Failed" || operation.Phase == "Error":
			return failed("", operation.Message)
		}
	}
	if !covered { // it is about to begin
		run = nil
	}
	return runplane.Evidence{Execution: capacity.Executing, Message: "Argo CD is applying it.", Run: run}, nil
}
