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
		Name: "argocd", Contract: 1, Format: 1, Engine: "argocd", Applied: "argocd", Available: "argocd",
		Kinds: []string{"cache", "redis", "postgresql", "mysql", "rabbitmq", "kafka", "attachment"},
	}
}

func (m module) File(o runplane.Order) string {
	return m.formats[o.Kind.Name].directory + "/" + o.Name + ".json"
}

func (m module) Render(o runplane.Order) ([]byte, error) {
	return runplane.Marshal(m.formats[o.Kind.Name].render(o))
}

func (m module) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	owner, p, err := m.formats[at.Kind.Name].parse(content)
	if err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, owner, p)
}

func (m module) Connection(o runplane.Order) any {
	if connection := m.formats[o.Kind.Name].connection; connection != nil {
		return connection(o)
	}
	return nil
}

// Observe asks the parent for the execution. What the Application of the Capacity then installs is
// the reconciliation. The parent applies the directory of the kind and has its name, as a2p-redis
// for platform/a2p-redis (platform/apps/).
func (m module) Observe(ctx context.Context, l runplane.Look) (e runplane.Evidence, err error) {
	s := runplane.NewSight(l, m.objects)
	if l.Accepted != "" {
		if e.Execution, e.Message, err = Delivered(ctx, s, m.commits, path.Base(m.formats[l.Kind.Name].directory), "Application", "argocd"); err != nil {
			return e, err
		}
	}
	if l.Kind == capacity.Attachment {
		e.Resources = m.attachmentResources(ctx, s)
	} else {
		e.Resources = m.resources(ctx, s)
	}
	return e, nil
}
