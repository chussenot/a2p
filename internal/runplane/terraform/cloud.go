package terraform

import (
	"context"
	"fmt"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// cloud makes what is in an account of AWS or in a project of Google Cloud. a2p has no identity there (ADR-0022): all
// that it knows of the resources is in the documents of the jobs, and as old as they are.
type cloud struct {
	module
	provider string
}

const onGCP = name + "-gcp"

// NewAWS is the module for what is made in an account of AWS.
func NewAWS(p Pipelines, o runplane.Objects) runplane.Module {
	return cloud{module{Module("aws"), p, o}, "aws"}
}

// NewGCP is the module for what is made in a project of Google Cloud.
func NewGCP(p Pipelines, o runplane.Objects) runplane.Module {
	return cloud{module{onGCP, p, o}, "gcp"}
}

func (m cloud) Describe() runplane.Description {
	return runplane.Description{
		Name: m.name, Contract: 3, Format: 2, Engine: "terraform", Applied: "gitlab", Available: "gitlab",
		Providers: map[string][]string{"object-storage": {m.provider}, "access": {m.provider}},
	}
}

// Connection has the names that terraform/modules gives.
func (m cloud) Connection(o runplane.Order) *runplane.Connection {
	if m.name == onGCP {
		return runplane.ConnectionOnGCP(o, audienceOf(o.Settings))
	}
	return runplane.ConnectionOnAWS(o)
}

// pods is what a placement on Google Cloud says to the module.
type pods struct {
	// Audience is for the pods of an access, and names the pool that knows them.
	Audience string `json:"audience"`
}

// audienceOf is empty when nothing readable was said.
func audienceOf(s *capacity.Settings) string {
	var p pods
	if s == nil || s.Placement == nil || capacity.DecodeStrict(s.Placement, &p) != nil {
		return ""
	}
	return p.Audience
}

func checkAudience(audience string) error {
	if !runplane.IsAudienceOnGCP(audience) {
		return fmt.Errorf("audience must be //iam.googleapis.com/projects/NUMBER/locations/global/workloadIdentityPools/POOL/providers/PROVIDER, or PROJECT.svc.id.goog for GKE: %q", audience)
	}
	return nil
}

// first is the resource of a kind that stands for all of them when nobody has said that they are gone.
var first = map[string]string{
	"aws object-storage": "aws_s3_bucket", "aws access": "aws_iam_role",
	"gcp object-storage": "google_storage_bucket", "gcp access": "google_storage_bucket_iam_member",
}

func (m cloud) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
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
		e.Resources = append(e.Resources, capacity.Resource{Kind: first[m.provider+" "+l.Kind.Name], Name: "this", State: capacity.Different})
	case l.OnMain && l.Kind.Name == "access":
		e.Resources = append(e.Resources, runplane.NewSight(l, m.objects).Granted(ctx))
	}
	return e, nil
}
