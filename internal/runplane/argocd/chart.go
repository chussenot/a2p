package argocd

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// Another module can have Argo CD install a chart of its own, whose placement says the same to it as one says to
// this module: which project, from where.

// RenderChart is the file of a Capacity that Argo CD installs from such a chart, which has a job that runs after
// the deletion.
func RenderChart(o runplane.Order, chart string, values any) ([]byte, error) {
	p, err := placeOf(o.Settings)
	if err != nil {
		return nil, err
	}
	a := newApplication(o, chart, values).withJobs()
	a.Spec.SyncPolicy.Retry.Refresh = true
	a.Spec.Project, a.Spec.Source.RepoURL, a.Spec.Source.TargetRevision = p.Project, p.Repository, p.Revision
	return runplane.Marshal(a)
}

// ReadChart reads the values of such a file, and returns its owner and what its placement said when it was decided.
func ReadChart(content []byte, values any) (owner string, placement []byte, err error) {
	a, err := parseApplication(content, values)
	p := place{a.Spec.Project, a.Spec.Source.RepoURL, a.Spec.Source.TargetRevision}
	placement, _ = json.Marshal(p) // strings: it cannot fail
	return a.Metadata.Annotations[capacity.OwnerAnnotation], placement, errors.Join(append(p.check(), err)...)
}

// ObserveChart is what became of such a file: whether the Application of its placement delivered it, and the
// Application that it is. What that one installed is for the module to look at: done says that Argo CD installed all of
// it once, so that what is missing went away since.
func ObserveChart(ctx context.Context, s *runplane.Sight, commits runplane.Commits, content []byte) (e runplane.Evidence, done bool, err error) {
	if e, err = Delivered(ctx, s, commits, "a2p-placement-"+s.Placement.Name, "Application", "argocd"); err != nil {
		return e, false, err
	}
	application, app, desired := observeApplication(ctx, s, content)
	application.Message = withoutPlace(s, application.Message)
	e.Resources = []capacity.Resource{application}
	last := app.Status.OperationState
	return e, last.Phase == "Succeeded" && reflect.DeepEqual(last.SyncResult.Source, desired), nil
}
