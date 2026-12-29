// Package argocd executes Capacities with Argo CD: a Capacity is an Application, which installs a chart
// of the repository with the values of the Capacity. An Application that a2p does not write holds the
// files of a kind and applies them: the parent.
package argocd

import (
	"context"
	"path"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

type module struct {
	commits runplane.Commits
	objects runplane.Objects
	formats map[string]format
}

// New is the module for a cache, the services and their attachments. It observes with what it is
// given, and does the rest without.
func New(c runplane.Commits, o runplane.Objects) runplane.Module { return module{c, o, formats} }

func (module) Describe() runplane.Description {
	return runplane.Description{
		Name: "argocd", Contract: 3, Format: 2, Engine: "argocd", Applied: "argocd", Available: "argocd",
		Kinds: []string{"cache", "redis", "postgresql", "mysql", "rabbitmq", "kafka", "attachment"},
		Providers: map[string][]string{
			"redis": inCluster, "postgresql": inCluster, "mysql": inCluster, "rabbitmq": inCluster, "kafka": inCluster, "attachment": inCluster,
		},
	}
}

// inCluster are the providers of what an Application installs in the cluster of Argo CD itself.
var inCluster = []string{"kubernetes"}

// directory has the files of a kind: from format 2 on one for each placement, so that each has its parent, with
// a project of its own.
func (m module) directory(o runplane.Order) string {
	if o.Format == 1 {
		return m.formats[o.Kind.Name].directory
	}
	return path.Join(runplane.Root, "argocd", o.Placement.Name, o.Kind.Name)
}

// parent is the name of the Application that applies the file.
func (m module) parent(o runplane.Order) string {
	if o.Format == 1 { // as a2p-redis for platform/a2p-redis
		return path.Base(m.directory(o))
	}
	return "a2p-placement-" + o.Placement.Name
}

func (m module) File(o runplane.Order) string { return m.directory(o) + "/" + o.Name + ".json" }

func (m module) Render(o runplane.Order) ([]byte, error) {
	a := m.formats[o.Kind.Name].render(o)
	if o.Format > 1 {
		p, err := placeOf(o.Settings)
		if err != nil {
			return nil, err
		}
		a.Spec.Project, a.Spec.Source.RepoURL, a.Spec.Source.TargetRevision = p.Project, p.Repository, p.Revision
	}
	return runplane.Marshal(a)
}

func (m module) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	found, err := m.formats[at.Kind.Name].parse(at, content)
	if err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, found, content, found.Owner, found.Parameters)
}

func (m module) Connection(o runplane.Order) *runplane.Connection {
	if connection := m.formats[o.Kind.Name].connection; connection != nil {
		return connection(o)
	}
	return nil
}

// Observe asks the parent (platform/apps/) for the execution. What the Application of the Capacity then
// installs is the reconciliation.
func (m module) Observe(ctx context.Context, l runplane.Look) (e runplane.Evidence, err error) {
	s := runplane.NewSight(l, m.objects)
	if l.Accepted != "" {
		if e, err = Delivered(ctx, s, m.commits, m.parent(l.Order), "Application", "argocd"); err != nil {
			return e, err
		}
	}
	if l.Kind == capacity.Attachment {
		e.Resources = m.attachmentResources(ctx, s)
	} else {
		e.Resources = m.resources(ctx, s)
	}
	for i := range e.Resources {
		e.Resources[i].Message = withoutPlace(s, e.Resources[i].Message)
	}
	return e, nil
}
