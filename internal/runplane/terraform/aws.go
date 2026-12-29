package terraform

import (
	"context"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// aws makes what is in an account of AWS. a2p has no identity there (ADR-0022): all that it knows of the resources is
// in the documents of the jobs, and as old as they are.
type aws struct{ module }

// NewAWS is the module for what is made in an account of AWS.
func NewAWS(p Pipelines, o runplane.Objects) runplane.Module {
	return aws{module{Module("aws"), p, o}}
}

func (m aws) Describe() runplane.Description {
	return runplane.Description{
		Name: m.name, Contract: 3, Format: 2, Engine: "terraform", Applied: "gitlab", Available: "gitlab",
		Providers: map[string][]string{"object-storage": {"aws"}, "access": {"aws"}},
	}
}

// Connection has the names that terraform/modules/aws gives.
func (aws) Connection(o runplane.Order) *runplane.Connection { return runplane.ConnectionOnAWS(o) }

func (m aws) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	if l.Accepted == "" || l.UID == "" { // nothing was made, or nobody knows whose file was here, which has names of its own
		return runplane.Evidence{Resources: []capacity.Resource{}}, nil
	}
	e, found, err := m.published(ctx, l, false)
	if err != nil {
		return e, err
	}
	e.Resources = []capacity.Resource{}
	ended := false
	if found != nil {
		for _, r := range found.Resources {
			resource := capacity.Resource{Kind: r.Type, Name: r.Name, State: r.State, Health: healths[r.Health]}
			if resource.Health == capacity.Broken {
				resource.Message = "The provider says that " + r.Type + " does not work."
			}
			e.Resources = append(e.Resources, resource)
		}
		if ended = found.Ended; !ended {
			e.At = found.EndedAt
		}
	}
	switch {
	case !l.OnMain && !ended && len(e.Resources) == 0: // nobody has said that it is gone
		e.Resources = append(e.Resources, capacity.Resource{Kind: map[string]string{"object-storage": "aws_s3_bucket", "access": "aws_iam_role"}[l.Kind.Name], Name: "this", State: capacity.Different})
	case l.OnMain && l.Kind.Name == "access":
		e.Resources = append(e.Resources, runplane.NewSight(l, m.objects).Granted(ctx))
	}
	return e, nil
}
