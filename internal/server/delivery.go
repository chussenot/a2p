package server

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
)

// application is what the server looks at in an Application of Argo CD.
type application struct {
	object
	Status struct {
		Sync struct {
			Revision string `json:"revision"`
		} `json:"sync"`
		Conditions     []applicationCondition `json:"conditions"`
		Resources      []syncedResource       `json:"resources"`
		OperationState struct {
			Phase     string `json:"phase"`
			Message   string `json:"message"`
			Operation struct {
				Sync struct {
					Revision string `json:"revision"`
				} `json:"sync"`
			} `json:"operation"`
			SyncResult struct {
				Revision  string           `json:"revision"`
				Resources []syncedResource `json:"resources"`
			} `json:"syncResult"`
		} `json:"operationState"`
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

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func applicationPath(name string) string {
	return "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications/" + name
}

// delivered reads the execution of a kind that Argo CD applies from the main checkout, with
// the Application that holds what agents requested. The Capacity's own entry comes first:
// the operation is the whole Application's, and the next one can be for somebody else.
//
// The table is in the design of add-capacity-crossplane, first match first.
func delivered(ctx context.Context, s *Server, r request, t *target, accepted, parent, kind, namespace string) (capacity.Execution, string, error) {
	const unknown = "Argo CD does not say whether it applied it."
	var app application
	switch ok, err := s.kube.Get(ctx, applicationPath(parent), &app); {
	case err != nil:
		r.log.Warn("kubernetes", "error", err.Error())
		return capacity.NotKnown, "Argo CD's Application " + parent + " could not be read.", nil
	case !ok:
		return capacity.NotKnown, "Argo CD has no Application " + parent + ".", nil
	}
	operation := app.Status.OperationState
	// Argo CD's own words can name another agent's Capacity: they are for the log.
	failed := func(own, theirs string) (capacity.Execution, string, error) {
		if own == "" {
			r.log.Warn("argocd", "application", parent, "message", theirs)
			own = "Argo CD could not apply what is on main. The owner has its message."
		}
		return capacity.NotExecuted, own, nil
	}
	for _, c := range app.Status.Conditions {
		if c.Type == "ComparisonError" {
			return failed("", c.Message)
		}
	}
	contains := func(revision string) (contained, known bool, err error) {
		if !commitPattern.MatchString(revision) { // Argo CD can also say HEAD, which GitLab resolves to its own
			return false, false, nil
		}
		contained, err = s.gitlab.Contains(ctx, revision, accepted)
		if errors.Is(err, gitlab.ErrUnknownCommit) {
			return false, false, nil
		}
		return contained, err == nil, err
	}
	compared, known, err := contains(app.Status.Sync.Revision)
	switch {
	case err != nil:
		return "", "", err
	case !known:
		return capacity.NotKnown, unknown, nil
	case !compared:
		return capacity.Awaiting, "Merged, and not in the checkout Argo CD reads yet: the owner runs scripts/gitlab.sh pull.", nil
	}
	name := t.kind.ResourceName(t.name)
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
	if entry == nil && !t.onMain || entry != nil && t.onMain && entry.Status == "Synced" {
		return capacity.Executed, "Argo CD applied it.", nil
	}
	revision := operation.SyncResult.Revision
	if revision == "" {
		revision = operation.Operation.Sync.Revision
	}
	covered, _, err := contains(revision)
	if err != nil {
		return "", "", err
	}
	if covered {
		result := own(operation.SyncResult.Resources)
		switch {
		case result != nil && result.Status == "SyncFailed":
			return failed(result.Message, operation.Message)
		case operation.Phase == "Succeeded":
			return capacity.Executed, "Argo CD applied it.", nil
		case operation.Phase == "Failed" || operation.Phase == "Error":
			return failed("", operation.Message)
		}
	}
	return capacity.Executing, "Argo CD is applying it.", nil
}
