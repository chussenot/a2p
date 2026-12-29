// Package terraform executes Capacities with Terraform, which GitLab CI runs on main. In format 1 a Capacity is an
// entry of the root module terraform/platform, and all of them have one state. In format 2 each has a file for
// cmd/a2p-terraform and a state of its own (ADR-0020).
package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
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
	// PushOf is the pipeline of the push that brought a commit to main, and false when there is none.
	PushOf(ctx context.Context, commit string) (gitlab.Pipeline, bool, error)
	// Job has no status when the pipeline has no such job.
	Job(ctx context.Context, p gitlab.Pipeline, name string) (gitlab.Job, error)
	// Artifact is a file that a job published, and false when it has none at this path.
	Artifact(ctx context.Context, j gitlab.Job, path string) ([]byte, bool, error)
}

type module struct {
	name    string
	gitlab  Pipelines
	objects runplane.Objects
}

// New is the module for the kind namespace. It observes with what it is given, and does the rest without.
func New(p Pipelines, o runplane.Objects) runplane.Module { return module{name, p, o} }

func (m module) Describe() runplane.Description {
	return runplane.Description{
		Name: m.name, Contract: 3, Format: 2, Engine: "terraform", Applied: "gitlab", Available: "kubernetes", Kinds: []string{"namespace"},
		Providers: map[string][]string{"namespace": {"kubernetes"}},
	}
}

// file is that of a Capacity in format 1, which terraform/platform reads.
type file struct {
	Owner      string              `json:"owner"`
	Parameters capacity.Parameters `json:"parameters"`
}

// CheckOffering wants the version of the root module and what that one asks for, and nothing else: what the jobs must
// know of a placement is in the project of their pipeline, where a2p cannot read it. On Google Cloud a2p has to know
// what it tells the pods of an access.
func (m module) CheckOffering(o capacity.Offering, places []capacity.Placement) []error {
	faults := m.checkSettings(o.Kind, o.Settings)
	for _, p := range places {
		if m.name == onGCP {
			if err := checkAudience(audienceOf(&capacity.Settings{Placement: p.Modules[m.name]})); err != nil {
				faults = append(faults, fmt.Errorf("the member %s of the placement %s: %w", m.name, p.Name, err))
			}
		} else if p.Modules[m.name] != nil {
			faults = append(faults, fmt.Errorf("the member %s of the placement %s: the module reads none, what its jobs need is in the project of their pipeline", m.name, p.Name))
		}
	}
	return faults
}

// wanted are the settings of a storage beside the version of its root module, all of them days, with the least and the
// most. Google Cloud keeps what a writer deletes, former versions too, which a writer on AWS cannot delete.
var wanted = map[string]map[string][2]int{
	"terraform-aws": {"expire_noncurrent_days": {1, 365}},
	"terraform-gcp": {"expire_noncurrent_days": {1, 365}, "soft_delete_days": {7, 90}},
}

func (m module) checkSettings(kind string, s capacity.Parameters) (faults []error) {
	var days map[string][2]int
	if kind == "object-storage" {
		days = wanted[m.name]
	}
	for _, setting := range slices.Sorted(maps.Keys(s)) {
		if _, known := days[setting]; setting != rootModule && !known {
			faults = append(faults, fmt.Errorf("the module %s has no setting %s for the kind %s", m.name, setting, kind))
		}
	}
	if version, _ := s[rootModule].(int); version < 1 {
		faults = append(faults, fmt.Errorf("the setting %s must be the version of a root module, from 1 on", rootModule))
	}
	for _, setting := range slices.Sorted(maps.Keys(days)) {
		if n, _ := s[setting].(int); n < days[setting][0] || n > days[setting][1] {
			faults = append(faults, fmt.Errorf("the setting %s must be a number of days from %d to %d", setting, days[setting][0], days[setting][1]))
		}
	}
	return faults
}

func (m module) File(o runplane.Order) string {
	if o.Format == 2 {
		return Directory(m.name, o.Placement.Name) + o.Kind.Name + "/" + o.Name + ".json"
	}
	return "terraform/platform/capacity/" + o.Name + ".json"
}

func (module) Render(o runplane.Order) ([]byte, error) {
	if o.Format != 2 {
		return runplane.Marshal(file{o.Owner, o.Parameters})
	}
	r := Request{Format: 2, Kind: o.Kind.Name, Name: o.Name, UID: o.UID, Owner: o.Owner, Parameters: o.Parameters}
	if o.Settings != nil {
		r.Settings, r.ServiceUID = o.Settings.Offering, o.Settings.Service
	}
	if o.Placement.Account != "" {
		r.Target = &Target{Account: o.Placement.Account, Region: o.Placement.Region, Audience: audienceOf(o.Settings)}
	}
	return runplane.Marshal(r)
}

func (m module) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	if at.Format == 2 {
		r, err := ReadRequest(Directory(m.name, at.Placement.Name), m.File(at), content)
		if err = errors.Join(append(m.checkSettings(at.Kind.Name, r.Settings), err)...); err != nil {
			return runplane.Order{}, err
		}
		at.UID, at.Settings = r.UID, &capacity.Settings{Offering: r.Settings, Service: r.ServiceUID}
		if m.name == onGCP {
			if r.Target == nil {
				return runplane.Order{}, errors.New("the file does not say its project")
			}
			if err := checkAudience(r.Target.Audience); err != nil {
				return runplane.Order{}, err
			}
			at.Settings.Placement, _ = json.Marshal(pods{r.Target.Audience}) // a string: it cannot fail
		}
		return runplane.ReadBack(m, at, content, r.Owner, r.Parameters)
	}
	var f file
	if err := capacity.DecodeStrict(content, &f); err != nil {
		return runplane.Order{}, err
	}
	return runplane.ReadBack(m, at, content, f.Owner, f.Parameters)
}

func (module) Connection(runplane.Order) *runplane.Connection { return nil }

func (m module) Observe(ctx context.Context, l runplane.Look) (e runplane.Evidence, err error) {
	switch {
	case l.Accepted == "":
	case l.Format != 2:
		e, err = m.execution(ctx, l.Accepted)
	case l.UID != "": // else nobody knows whose file was here, and nothing of it can touch another Capacity
		e, _, err = m.published(ctx, l, true)
	}
	if err != nil {
		return e, err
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

// uidAnnotation has the id of the Capacity, from format 2 on.
const uidAnnotation = "a2p.chussenot.github.io/uid"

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
				namespace.Metadata.Annotations[capacity.OwnerAnnotation] == s.Owner &&
				(s.Format != 2 || namespace.Metadata.Annotations[uidAnnotation] == s.UID)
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
