package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
)

// observer reads what became of a Capacity after the merge.
type observer struct {
	executes, provides string // the sources of the conditions Applied and Available
	execution          func(ctx context.Context, s *Server, r request, t *target, accepted string) (capacity.Execution, string, error)
	resources          func(ctx context.Context, s *Server, r request, t *target) []capacity.Resource
}

var observers = map[string]observer{
	"namespace":    {"gitlab", "kubernetes", terraformExecution, namespaceResources},
	"gitlab-group": {"argocd", "crossplane", groupExecution, groupResources},
	"cache":        {"argocd", "argocd", cacheExecution, cacheResources},
}

const (
	applyJob     = "apply terraform/platform" // templates/terraform.yml
	maxPipelines = 20
)

// terraformExecution looks for an apply of a commit that contains the accepted one. Each
// apply covers all of main, so one success is enough, whatever came later.
func terraformExecution(ctx context.Context, s *Server, _ request, _ *target, accepted string) (capacity.Execution, string, error) {
	pipelines, err := s.gitlab.Pipelines(ctx)
	if err != nil {
		return "", "", err
	}
	state, message := capacity.Awaiting, "No pipeline has started to apply it."
	newest := true
	for i, p := range pipelines {
		if i == maxPipelines {
			return capacity.NotKnown, fmt.Sprintf("None of the last %d pipelines applied it.", maxPipelines), nil
		}
		contains, err := s.gitlab.Contains(ctx, p.SHA, accepted)
		if err != nil && !errors.Is(err, gitlab.ErrUnknownCommit) {
			return "", "", err
		}
		if !contains {
			break
		}
		status, err := s.gitlab.JobStatus(ctx, p.ID, applyJob)
		if err != nil {
			return "", "", err
		}
		var e capacity.Execution
		switch status {
		case "":
			continue // this push did not touch Terraform
		case "success":
			return capacity.Executed, fmt.Sprintf("Pipeline %d applied it.", p.ID), nil
		case "running", "canceling":
			e = capacity.Executing
		case "failed":
			e = capacity.NotExecuted
		case "canceled", "skipped":
			e = capacity.Canceled
		default:
			e = capacity.Awaiting
		}
		if newest {
			state, message, newest = e, fmt.Sprintf("The job \"%s\" of pipeline %d is %s.", applyJob, p.ID, status), false
		}
	}
	return state, message, nil
}

// object is what the server looks at in any resource.
type object struct {
	Metadata struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Hard map[string]string `json:"hard"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

// observe reads one resource. matches is asked only when main wants the resource: whatever
// is left after a release differs from what main asks for.
func (s *Server) observe(ctx context.Context, r request, t *target, kind, name, path string, into any, matches func() bool) capacity.Resource {
	resource := capacity.Resource{Kind: kind, Name: name, State: capacity.Different, Health: capacity.Working}
	ok, err := s.kube.Get(ctx, path, into)
	switch {
	case err != nil:
		r.log.Warn("kubernetes", "error", err.Error())
		resource.State = capacity.Unread
	case !ok:
		resource.State = capacity.Absent
	case t.onMain && matches():
		resource.State = capacity.Matching
	}
	return resource
}

func namespaceResources(ctx context.Context, s *Server, r request, t *target) []capacity.Resource {
	name := t.kind.ResourceName(t.name)
	path := "/api/v1/namespaces/" + name
	var namespace, quota, limits object
	return []capacity.Resource{
		s.observe(ctx, r, t, "Namespace", name, path, &namespace, func() bool {
			return namespace.Status.Phase == "Active" &&
				namespace.Metadata.Labels["app.kubernetes.io/managed-by"] == "terraform" &&
				namespace.Metadata.Annotations[capacity.OwnerAnnotation] == t.owner
		}),
		s.observe(ctx, r, t, "ResourceQuota", "capacity", path+"/resourcequotas/capacity", &quota, func() bool {
			memory := fmt.Sprintf("%vMi", t.parameters["memory_mib"])
			return maps.EqualFunc(quota.Spec.Hard, map[string]string{
				"requests.cpu":    fmt.Sprintf("%vm", t.parameters["cpu_millicores"]),
				"requests.memory": memory,
				"limits.memory":   memory,
				"pods":            fmt.Sprint(t.parameters["pods"]),
			}, sameQuantity)
		}),
		s.observe(ctx, r, t, "LimitRange", "defaults", path+"/limitranges/defaults", &limits, func() bool { return true }),
	}
}

var (
	quantityPattern = regexp.MustCompile(`^([0-9.]+(?:[eE][+-]?[0-9]{1,3})?)([numkMGTPE]|[KMGTPE]i)?$`)
	// Exponents of 10 and of 2.
	decimalSuffix = map[string]int64{"n": -9, "u": -6, "m": -3, "": 0, "k": 3, "M": 6, "G": 9, "T": 12, "P": 15, "E": 18}
	binarySuffix  = map[string]uint{"Ki": 10, "Mi": 20, "Gi": 30, "Ti": 40, "Pi": 50, "Ei": 60}
)

// sameQuantity compares two Kubernetes quantities by value: 2000m is 2, and 1024Mi is 1Gi.
func sameQuantity(a, b string) bool {
	x, y := quantity(a), quantity(b)
	return x != nil && y != nil && x.Cmp(y) == 0
}

func quantity(s string) *big.Rat {
	m := quantityPattern.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	v, ok := new(big.Rat).SetString(m[1])
	if !ok {
		return nil
	}
	if shift, ok := binarySuffix[m[2]]; ok {
		return v.Mul(v, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), shift)))
	}
	exponent := decimalSuffix[m[2]]
	power := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(max(exponent, -exponent)), nil))
	if exponent < 0 {
		return v.Quo(v, power)
	}
	return v.Mul(v, power)
}

func sortedKeys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }
