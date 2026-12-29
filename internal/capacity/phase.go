package capacity

import (
	"fmt"
	"maps"
	"time"
)

// Phases of a Capacity.
const (
	Requested    = "requested"
	Rejected     = "rejected"
	Provisioning = "provisioning"
	Reconciling  = "reconciling"
	Ready        = "ready"
	Degraded     = "degraded"
	Drifted      = "drifted"
	Failed       = "failed"
	Releasing    = "releasing"
	Released     = "released"
	Unknown      = "unknown"
)

// Way is how a Capacity is made: by which module of the run plane, in which format of its file, and in
// which placement.
type Way struct {
	Module    string
	Format    int
	Placement string
}

// Ways are those that a program can read: the formats of each module up to this one, in these placements. What
// their names stand for goes with them: a program with another configuration would look elsewhere.
type Ways struct {
	Formats    map[string]int   `json:"formats"`
	Placements map[string]Place `json:"placements"`
}

// In are the same ways, but only in the placements of one cluster.
func (w Ways) In(cluster string) Ways {
	w.Placements = maps.Clone(w.Placements)
	maps.DeleteFunc(w.Placements, func(_ string, p Place) bool { return p.Cluster != cluster })
	return w
}

// Execution is what the system that applies main did with the accepted revision. Its values
// are the reasons that are reported.
type Execution string

// The states of an execution. The zero value means that there is no accepted revision.
const (
	Awaiting    Execution = "awaiting_execution"
	Executing   Execution = "executing"
	Executed    Execution = "executed"
	NotExecuted Execution = "execution_failed"
	Canceled    Execution = "execution_canceled"
	NotKnown    Execution = "execution_unknown"
)

// ChangeState is the state of a merge request.
type ChangeState string

// The states of a change.
const (
	Open   ChangeState = "open"
	Merged ChangeState = "merged"
	Closed ChangeState = "closed"
)

// ResourceState compares a live resource with what main asks for.
type ResourceState string

// The states of a resource. Unread means that its system did not answer.
const (
	Matching  ResourceState = "matching"
	Different ResourceState = "different"
	Absent    ResourceState = "absent"
	Unread    ResourceState = "unknown"
)

// Health is what the provider of a matching resource says about it.
type Health int

// The healths of a resource. The zero value is the careful one.
const (
	Pending Health = iota
	Working
	Broken
)

// Resource is one live resource of a Capacity.
type Resource struct {
	Kind    string        `json:"kind"`
	Name    string        `json:"name"`
	State   ResourceState `json:"state"`
	Health  Health        `json:"-"`
	Message string        `json:"-"`
	// Owned is made by another resource of the Capacity, which answers for it as long as main
	// wants the Capacity.
	Owned bool `json:"-"`
	// Err is why the resource is Unread.
	Err error `json:"-"`
}

// Facts are everything the phase depends on, read for one request.
type Facts struct {
	OnMain bool
	// Action and State of the latest change, empty when there is none.
	Action string
	State  ChangeState

	Execution        Execution
	ExecutionMessage string
	ExecutionSource  string

	Resources       []Resource
	AvailableSource string

	// EvidenceAt is when an engine wrote down what it found, zero when all of it was read for this request.
	// EvidenceOld says that its placement does not allow this age.
	EvidenceAt  time.Time
	EvidenceOld bool
}

// Condition is one of the three facts behind a phase, with the system it comes from.
type Condition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Source  string `json:"source"`
}

// Status is what the facts amount to.
type Status struct {
	Phase      string
	Reason     string
	Conditions []Condition
}

// Decide applies the phase table of the design, first match first. It returns false when
// nothing is known of the Capacity.
func Decide(f Facts) (Status, bool) {
	phase, reason, message := decide(f)
	if phase == "" {
		return Status{}, false
	}
	s := Status{phase, reason, []Condition{accepted(f), applied(f, reason), available(f, phase, reason, message)}}
	if f.EvidenceOld && phase != Requested && phase != Rejected { // which rest on GitLab alone
		s.Phase, s.Reason = Unknown, evidenceStale
		for i, c := range s.Conditions[1:] {
			s.Conditions[i+1].Status, s.Conditions[i+1].Reason = "Unknown", evidenceStale
			s.Conditions[i+1].Message = fmt.Sprintf("The last evidence is of %s. It was %s then: %s", f.EvidenceAt.UTC().Format(time.RFC3339), c.Status, c.Message)
		}
	}
	return s, true
}

// evidenceStale is the reason of a phase that nobody can tell: a2p looked, and the last word of the engine is
// too old.
const evidenceStale = "evidence_stale"

func decide(f Facts) (phase, reason, message string) {
	exists, matching, wanted, unread := 0, 0, 0, false
	health, healthMessage, silence, difference := Working, "", "", "The resources differ from what was applied."
	for _, r := range f.Resources {
		if f.OnMain && r.Owned {
			continue
		}
		wanted++
		if (r.State == Different || r.State == Absent) && r.Message != "" {
			difference = r.Message
		}
		switch r.State {
		case Unread:
			unread, silence = true, r.Message
		case Matching:
			matching++
			exists++
			if r.Health == Broken || r.Health == Pending && health == Working {
				health, healthMessage = r.Health, r.Message
			}
		case Different:
			exists++
		}
	}
	ended := f.Execution == NotExecuted || f.Execution == Canceled
	execution := string(f.Execution)

	if !f.OnMain {
		switch {
		case f.Action == "":
			return "", "", ""
		case f.Action == Create && f.State == Open:
			return Requested, "awaiting_merge", "The merge request is not merged."
		case f.Action == Create && f.State == Closed:
			return Rejected, "closed_without_merge", "The merge request was closed without being merged."
		case unread:
			return Unknown, "kubernetes_unavailable", silence
		case exists == 0 && f.Execution == Executed:
			return Released, "resources_gone", "No resource is left."
		case exists == 0:
			return Releasing, execution, "No resource is left, but the removal was not executed yet."
		case ended:
			return Failed, "release_failed", "The removal was not executed and resources are left."
		case f.Execution == Executed:
			return Releasing, "awaiting_provider", "Resources are being removed."
		default:
			return Releasing, execution, "Resources are left."
		}
	}
	switch {
	case unread:
		return Unknown, "kubernetes_unavailable", silence
	case matching > 0 && matching == wanted:
		switch health {
		case Working:
			return Ready, "observed", "Every resource matches and works."
		case Broken:
			return Degraded, "provider_error", healthMessage
		default:
			if healthMessage == "" {
				healthMessage = "The provider has not reported success yet."
			}
			return Reconciling, "awaiting_provider", healthMessage
		}
	case f.Execution == Awaiting || f.Execution == Executing:
		return Provisioning, execution, "The resources do not match yet."
	case f.Execution == NotExecuted && matching > 0:
		return Failed, "partially_applied", "Some resources match and others do not."
	case ended:
		return Failed, execution, "The resources do not match."
	case f.Execution == Executed:
		return Drifted, "differs_from_main", difference
	default:
		return Unknown, string(NotKnown), "The resources do not match, and whether main was applied is not known."
	}
}

func accepted(f Facts) Condition {
	if f.OnMain {
		return Condition{"Accepted", "True", "on_main", "The file is on main.", "gitlab"}
	}
	return Condition{"Accepted", "False", "not_on_main", "There is no file on main.", "gitlab"}
}

func applied(f Facts, reason string) Condition {
	c := Condition{"Applied", "False", string(f.Execution), f.ExecutionMessage, f.ExecutionSource}
	switch {
	case !f.OnMain && f.Action == Create && f.State != Merged:
		c.Reason, c.Message = reason, "Nothing was accepted, so nothing is executed."
	case f.Execution == Executed:
		c.Status = "True"
	case f.Execution == NotKnown || f.Execution == "":
		c.Status, c.Reason = "Unknown", string(NotKnown)
	}
	return c
}

func available(f Facts, phase, reason, message string) Condition {
	c := Condition{"Available", "False", reason, message, f.AvailableSource}
	switch {
	case phase == Ready:
		c.Status = "True"
	case reason == "kubernetes_unavailable":
		c.Status = "Unknown"
	}
	return c
}

// NameIsFree says whether the name can be given to an agent, once the caller knows that every
// resource was read. A removal that was not executed keeps the name: its resources, or a
// creation still queued, would go to the next owner.
func NameIsFree(f Facts) bool {
	if f.OnMain || f.State == Open || f.EvidenceOld {
		return false
	}
	for _, r := range f.Resources {
		if r.State != Absent {
			return false
		}
	}
	return f.Execution == "" || f.Execution == Executed
}
