// Package crossplane executes Capacities with Crossplane: a Capacity is an object of Crossplane, which
// Argo CD applies from main.
package crossplane

import (
	"context"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
)

type module struct {
	commits runplane.Commits
	objects runplane.Objects
}

// New is the module for the kind gitlab-group. It observes with what it is given, and does the rest without.
func New(c runplane.Commits, o runplane.Objects) runplane.Module { return module{c, o} }

func (module) Describe() runplane.Description {
	return runplane.Description{
		Name: "crossplane", Contract: 3, Format: 1, Engine: "crossplane", Applied: "argocd", Available: "crossplane", Kinds: []string{"gitlab-group"},
	}
}

// groupNamespace is the namespace of the objects of the kind gitlab-group.
const groupNamespace = "a2p-groups"

// file is Crossplane's object for a GitLab group, with only what a2p writes in it.
type file struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name        string            `json:"name"`
		Namespace   string            `json:"namespace"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		ProviderConfigRef struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"providerConfigRef"`
		ForProvider struct {
			Name        string `json:"name"`
			Path        string `json:"path"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			// GitLab only schedules a removal: Crossplane does not wait days for it.
			RemoveFinalizerOnPendingDeletion bool `json:"removeFinalizerOnPendingDeletion"`
		} `json:"forProvider"`
	} `json:"spec"`
}

// CheckOffering has nothing to check: the module makes what the code offers, and names no provider.
func (module) CheckOffering(capacity.Offering, []capacity.Placement) []error { return nil }

func (module) File(o runplane.Order) string { return "platform/a2p-groups/" + o.Name + ".json" }

func (module) Render(o runplane.Order) ([]byte, error) {
	g := file{APIVersion: "groups.gitlab.m.crossplane.io/v1alpha1", Kind: "Group"}
	g.Metadata.Name, g.Metadata.Namespace = o.ResourceName(), groupNamespace
	g.Metadata.Annotations = map[string]string{capacity.OwnerAnnotation: o.Owner}
	g.Spec.ProviderConfigRef.Kind, g.Spec.ProviderConfigRef.Name = "ClusterProviderConfig", "default"
	f := &g.Spec.ForProvider
	f.Name, f.Path, f.Visibility, f.RemoveFinalizerOnPendingDeletion = g.Metadata.Name, g.Metadata.Name, "private", true
	f.Description, _ = o.Parameters["description"].(string)
	return runplane.Marshal(g)
}

func (m module) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	var g file
	if err := capacity.DecodeStrict(content, &g); err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, g.Metadata.Annotations[capacity.OwnerAnnotation], capacity.Parameters{"description": g.Spec.ForProvider.Description})
}

func (module) Connection(runplane.Order) *runplane.Connection { return nil }

func (m module) Observe(ctx context.Context, l runplane.Look) (e runplane.Evidence, err error) {
	s := runplane.NewSight(l, m.objects)
	if l.Accepted != "" {
		if e, err = argocd.Delivered(ctx, s, m.commits, "a2p-groups", "Group", groupNamespace); err != nil {
			return e, err
		}
	}
	e.Resources = resources(ctx, s)
	return e, nil
}

// group is what the module looks at in Crossplane's object. Crossplane adds fields to the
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

func resources(ctx context.Context, s *runplane.Sight) []capacity.Resource {
	name := s.ResourceName()
	path := "/apis/groups.gitlab.m.crossplane.io/v1alpha1/namespaces/" + groupNamespace + "/groups/" + name
	var g group
	resource := s.Resource(ctx, "Group", name, path, &g, func() bool {
		f := g.Spec.ForProvider
		return g.Metadata.DeletionTimestamp == "" && f.Path == name && f.Visibility == "private" &&
			f.Description == s.Parameters["description"] && g.Metadata.Annotations[capacity.OwnerAnnotation] == s.Owner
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
