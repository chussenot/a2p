// Package terraform executes Capacities with Terraform, which GitLab CI runs on main: a Capacity is
// an entry of the root module terraform/platform, and all of them have one state.
package terraform

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"strconv"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
)

// Pipelines is what the module asks of GitLab.
type Pipelines interface {
	runplane.Commits
	// Pipelines are those of main, the newest first.
	Pipelines(context.Context) ([]gitlab.Pipeline, error)
	// Job has no status when the pipeline has no such job.
	Job(ctx context.Context, p gitlab.Pipeline, name string) (gitlab.Job, error)
}

type module struct {
	gitlab  Pipelines
	objects runplane.Objects
}

// New is the module for the kind namespace. It observes with what it is given, and does the rest without.
func New(p Pipelines, o runplane.Objects) runplane.Module { return module{p, o} }

func (module) Describe() runplane.Description {
	return runplane.Description{
		Name: "terraform", Contract: 2, Format: 1, Engine: "terraform", Applied: "gitlab", Available: "kubernetes", Kinds: []string{"namespace"},
	}
}

// file is that of a Capacity, which terraform/platform reads.
type file struct {
	Owner      string              `json:"owner"`
	Parameters capacity.Parameters `json:"parameters"`
}

// CheckOffering has nothing to check: the module makes what the code offers, and names no provider.
func (module) CheckOffering(capacity.Offering, []capacity.Placement) []error { return nil }

func (module) File(o runplane.Order) string { return "terraform/platform/capacity/" + o.Name + ".json" }

func (module) Render(o runplane.Order) ([]byte, error) {
	return runplane.Marshal(file{o.Owner, o.Parameters})
}

func (m module) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	var f file
	if err := capacity.DecodeStrict(content, &f); err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, f.Owner, f.Parameters)
}

func (module) Connection(runplane.Order) any { return nil }

func (m module) Observe(ctx context.Context, l runplane.Look) (e runplane.Evidence, err error) {
	if l.Accepted != "" {
		if e, err = m.execution(ctx, l.Accepted); err != nil {
			return e, err
		}
	}
	e.Resources = resources(ctx, runplane.NewSight(l, m.objects))
	return e, nil
}

const (
	applyJob     = "apply terraform/platform" // templates/terraform.yml
	maxPipelines = 20
)

// execution looks for an apply of a commit that contains the accepted one. Each
// apply covers all of main, so one success is enough, whatever came later. Otherwise an apply
// that runs counts before one that waits, and both before those that ended.
func (m module) execution(ctx context.Context, accepted string) (runplane.Evidence, error) {
	pipelines, err := m.gitlab.Pipelines(ctx)
	if err != nil {
		return runplane.Evidence{}, err
	}
	best := runplane.Evidence{Execution: capacity.Awaiting, Message: "No pipeline has started to apply it."}
	found := 0
	for i, p := range pipelines {
		if i == maxPipelines {
			return runplane.Evidence{Execution: capacity.NotKnown, Message: fmt.Sprintf("None of the last %d pipelines applied it.", maxPipelines), Run: best.Run}, nil
		}
		contains, err := m.gitlab.Contains(ctx, p.SHA, accepted)
		if err != nil && !errors.Is(err, gitlab.ErrUnknownCommit) {
			return runplane.Evidence{}, err
		}
		if !contains {
			break
		}
		job, err := m.gitlab.Job(ctx, p, applyJob)
		if err != nil {
			return runplane.Evidence{}, err
		}
		e, rank := capacity.Awaiting, 2
		run := &runplane.Run{ID: strconv.Itoa(p.ID), URL: p.WebURL, Revision: p.SHA, Began: job.Started, Ended: job.Finished}
		switch job.Status {
		case "":
			continue // this push did not touch Terraform
		case "success":
			return runplane.Evidence{Execution: capacity.Executed, Message: fmt.Sprintf("Pipeline %d applied it.", p.ID), Run: run}, nil
		case "running", "canceling":
			e, rank = capacity.Executing, 3
		case "failed":
			e, rank = capacity.NotExecuted, 1
		case "canceled", "skipped":
			e, rank = capacity.Canceled, 1
		}
		if rank > found {
			found = rank
			best = runplane.Evidence{Execution: e, Message: fmt.Sprintf("The job \"%s\" of pipeline %d is %s.", applyJob, p.ID, job.Status), Run: run}
		}
	}
	return best, nil
}

// object is what the module looks at in any resource.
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

func resources(ctx context.Context, s *runplane.Sight) []capacity.Resource {
	name := s.ResourceName()
	path := "/api/v1/namespaces/" + name
	var namespace, quota, limits object
	return []capacity.Resource{
		s.Resource(ctx, "Namespace", name, path, &namespace, func() bool {
			return namespace.Status.Phase == "Active" &&
				namespace.Metadata.Labels["app.kubernetes.io/managed-by"] == "terraform" &&
				namespace.Metadata.Annotations[capacity.OwnerAnnotation] == s.Owner
		}),
		s.Resource(ctx, "ResourceQuota", "capacity", path+"/resourcequotas/capacity", &quota, func() bool {
			memory := fmt.Sprintf("%vMi", s.Parameters["memory_mib"])
			return maps.EqualFunc(quota.Spec.Hard, map[string]string{
				"requests.cpu":    fmt.Sprintf("%vm", s.Parameters["cpu_millicores"]),
				"requests.memory": memory,
				"limits.memory":   memory,
				"pods":            fmt.Sprint(s.Parameters["pods"]),
			}, sameQuantity)
		}),
		s.Resource(ctx, "LimitRange", "defaults", path+"/limitranges/defaults", &limits, func() bool { return true }),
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
