package server

import (
	"context"
	"log/slog"

	"github.com/chussenot/a2p/internal/capacity"
)

func groupExecution(ctx context.Context, s *Server, log *slog.Logger, t *target, accepted string) (capacity.Execution, string, error) {
	return delivered(ctx, s, log, t, accepted, "a2p-groups", "Group", capacity.GroupNamespace)
}

// group is what the server looks at in Crossplane's object. Crossplane adds fields to the
// spec, so only those a2p writes are compared.
type group struct {
	Metadata struct {
		Annotations       map[string]string `json:"annotations"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
		Generation        int64             `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		ForProvider struct {
			Path        string `json:"path"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
		} `json:"forProvider"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type               string `json:"type"`
			Status             string `json:"status"`
			Message            string `json:"message"`
			ObservedGeneration int64  `json:"observedGeneration"`
		} `json:"conditions"`
	} `json:"status"`
}

func groupResources(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource {
	name := t.kind.ResourceName(t.name)
	path := "/apis/groups.gitlab.m.crossplane.io/v1alpha1/namespaces/" + capacity.GroupNamespace + "/groups/" + name
	var g group
	resource := s.observe(ctx, log, t, "Group", name, path, &g, func() bool {
		f := g.Spec.ForProvider
		return g.Metadata.DeletionTimestamp == "" && f.Path == name && f.Visibility == "private" &&
			f.Description == t.parameters["description"] && g.Metadata.Annotations[capacity.OwnerAnnotation] == t.owner
	})
	if resource.State == capacity.Matching {
		resource.Health, resource.Message = g.health()
	}
	return []capacity.Resource{resource}
}

// health is what Crossplane says of the object as it is now: Synced is about a generation,
// Ready is not.
func (g group) health() (capacity.Health, string) {
	synced, ready := false, false
	for _, c := range g.Status.Conditions {
		switch {
		case c.Type == "Synced" && c.ObservedGeneration == g.Metadata.Generation:
			if c.Status == "False" {
				return capacity.Broken, "Crossplane: " + c.Message
			}
			synced = c.Status == "True"
		case c.Type == "Ready":
			ready = c.Status == "True"
		}
	}
	if synced && ready {
		return capacity.Working, ""
	}
	return capacity.Pending, "Crossplane has not reported the group as ready yet."
}
