package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/big"
	"regexp"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/upstream"
)

// observer reads what became of a Capacity after the merge.
type observer struct {
	execution func(ctx context.Context, s *Server, log *slog.Logger, t *target, accepted string) (capacity.Execution, string, error)
	resources func(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource
}

var observers = map[string]observer{
	"namespace":    {terraformExecution, namespaceResources},
	"gitlab-group": {groupExecution, groupResources},
	"cache":        {cacheExecution, cacheResources},
	"redis":        {cacheExecution, cacheResources}, // the observation of a redis is that of a cache
	"postgresql":   {cacheExecution, cacheResources}, // and so is that of every service
	"mysql":        {cacheExecution, cacheResources},
	"rabbitmq":     {cacheExecution, cacheResources},
	"kafka":        {cacheExecution, cacheResources},
	"attachment":   {cacheExecution, attachmentResources},
}

const (
	applyJob     = "apply terraform/platform" // templates/terraform.yml
	maxPipelines = 20
)

// terraformExecution looks for an apply of a commit that contains the accepted one. Each
// apply covers all of main, so one success is enough, whatever came later. Otherwise an apply
// that runs counts before one that waits, and both before those that ended.
func terraformExecution(ctx context.Context, s *Server, _ *slog.Logger, t *target, accepted string) (capacity.Execution, string, error) {
	pipelines, err := s.gitlab.Pipelines(ctx)
	if err != nil {
		return "", "", err
	}
	state, message := capacity.Awaiting, "No pipeline has started to apply it."
	found := 0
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
		status, err := s.gitlab.JobStatus(ctx, p, applyJob)
		if err != nil {
			return "", "", err
		}
		e, rank := capacity.Awaiting, 2
		switch status {
		case "":
			continue // this push did not touch Terraform
		case "success":
			t.pipeline = &p
			return capacity.Executed, fmt.Sprintf("Pipeline %d applied it.", p.ID), nil
		case "running", "canceling":
			e, rank = capacity.Executing, 3
		case "failed":
			e, rank = capacity.NotExecuted, 1
		case "canceled", "skipped":
			e, rank = capacity.Canceled, 1
		}
		if rank > found {
			t.pipeline = &p
			state, message, found = e, fmt.Sprintf("The job \"%s\" of pipeline %d is %s.", applyJob, p.ID, status), rank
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

// live reads an object from Kubernetes, unless that did not answer during this observation: each such
// call can take 10 seconds, in which others wait to be observed.
func (s *Server) live(ctx context.Context, t *target, path string, into any) (bool, error) {
	if t.silent != nil {
		return false, t.silent
	}
	ok, err := s.kube.Get(ctx, path, into)
	if errors.Is(err, upstream.ErrUnavailable) {
		t.silent = err
	}
	return ok, err
}

// observe reads one resource. matches is asked only when main wants the resource: whatever
// is left after a release differs from what main asks for.
func (s *Server) observe(ctx context.Context, log *slog.Logger, t *target, kind, name, path string, into any, matches func() bool) capacity.Resource {
	resource := capacity.Resource{Kind: kind, Name: name, State: capacity.Different, Health: capacity.Working}
	ok, err := s.live(ctx, t, path, into)
	switch {
	case err != nil:
		log.Warn("kubernetes", "error", err.Error())
		resource.State, resource.Err, resource.Message = capacity.Unread, err, "Kubernetes refused the server's request."
		if errors.Is(err, upstream.ErrUnavailable) {
			resource.Message = "Kubernetes did not answer."
		}
	case !ok:
		resource.State = capacity.Absent
	case t.onMain && matches():
		resource.State = capacity.Matching
	}
	return resource
}

func namespaceResources(ctx context.Context, s *Server, log *slog.Logger, t *target) []capacity.Resource {
	name := t.kind.ResourceName(t.name)
	path := "/api/v1/namespaces/" + name
	var namespace, quota, limits object
	return []capacity.Resource{
		s.observe(ctx, log, t, "Namespace", name, path, &namespace, func() bool {
			return namespace.Status.Phase == "Active" &&
				namespace.Metadata.Labels["app.kubernetes.io/managed-by"] == "terraform" &&
				namespace.Metadata.Annotations[capacity.OwnerAnnotation] == t.owner
		}),
		s.observe(ctx, log, t, "ResourceQuota", "capacity", path+"/resourcequotas/capacity", &quota, func() bool {
			memory := fmt.Sprintf("%vMi", t.parameters["memory_mib"])
			return maps.EqualFunc(quota.Spec.Hard, map[string]string{
				"requests.cpu":    fmt.Sprintf("%vm", t.parameters["cpu_millicores"]),
				"requests.memory": memory,
				"limits.memory":   memory,
				"pods":            fmt.Sprint(t.parameters["pods"]),
			}, sameQuantity)
		}),
		s.observe(ctx, log, t, "LimitRange", "defaults", path+"/limitranges/defaults", &limits, func() bool { return true }),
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
