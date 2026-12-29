// Package runplane is the contract between the control plane, which decides what a Capacity is, and
// the modules that execute one through an engine: Terraform, Crossplane or Argo CD (ADR-0018). A
// module turns a Capacity into the content of one file and reads what became of it. It writes
// nothing: the control plane delivers every file. Specified in openspec, capability run-plane.
package runplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/upstream"
)

// Contract is the version of Module. A module that was written for another one is refused when the
// program starts.
const Contract = 4

// Root is the directory of the files that have a module and a placement in their path:
// capacity/<module>/<placement>/<kind>/<name>.json. Format 1 has the paths from before.
const Root = "capacity"

// Order is a Capacity as the control plane decided it: all that a module may know of it.
type Order struct {
	Kind *capacity.Kind
	Name string
	// UID is the id that a2p gave the Capacity: another one of this name later has another. A file of format 1
	// does not say it.
	UID string
	// Format is that of the file: the control plane says it for a new one, and has it on record for
	// one that exists.
	Format int
	// Placement is where it is made. A file of format 1 says nothing of it: that is capacity.Local. What the
	// configuration says to the module about it now is not there: what counts is in the Settings.
	Placement capacity.Placement
	// Settings are those that were decided when it was requested, nil for format 1.
	Settings *capacity.Settings
	// Owner is the id of the agent, for an annotation or a tag. A module decides nothing from it.
	Owner      string
	Parameters capacity.Parameters
}

// ResourceName is the name of the resources of the Capacity.
func (o Order) ResourceName() string { return o.Kind.ResourceName(o.Name) }

// Description is what a module says of itself.
type Description struct {
	Name     string // unique among the modules
	Contract int    // the Contract it was written for
	Engine   string // what agents read as the provisioner
	// Applied and Available are the sources of the conditions of these names: who applies main, and
	// who says what became of the resources.
	Applied, Available string
	// Kinds are those of which the module makes what the code offers, in the first format.
	Kinds []string
	// Providers are those of the placements in which it makes a kind, for what a configuration offers.
	Providers map[string][]string
	// Format is the newest format of its files. A module reads and writes every one from 1 on: another
	// content for the same Capacity is a new format, and no file is rewritten for it.
	Format int
}

// Look is one question about a Capacity.
type Look struct {
	Order
	OnMain bool // false once the file is gone
	// Accepted is the last commit of main that touched the file. Without one, nothing was to be
	// executed.
	Accepted string
	// Cluster is that of the placement. A module reads no other one.
	Cluster Objects
	Log     *slog.Logger
}

// Evidence is what a module found. The control plane makes the phase of it, by the same rules for
// every module.
type Evidence struct {
	Execution capacity.Execution // of the accepted commit, empty when there is none
	Message   string
	Run       *Run // which one is meant, nil while there is none
	Resources []capacity.Resource
	// Made is when that was made which holds what the Capacity keeps, as its engine says it. It is empty while it does
	// not work, and when nobody says. Another one later: somebody had removed it, and what it held is lost.
	Made string
	// At is when the oldest part was true that the module did not read for this Look, but that its engine wrote
	// down. Zero when there is no such part, or when it says that the Capacity has ended, which stays true.
	At time.Time
}

// Run is an execution of a commit that has the accepted one behind it.
type Run struct {
	ID       string // unique in its engine
	URL      string // of its page, when it has one
	Revision string // the commit it worked on
	// When it began and ended, zero while the engine does not say.
	Began, Ended time.Time
}

// Connection is what a client needs to use a Capacity: references only, never a credential. Its JSON is what the
// API says from 2027-01-01 on.
type Connection struct {
	Interface string `json:"interface"` // that of the kind
	// Attributes has the names that the kind lists, with strings and whole numbers.
	Attributes map[string]any `json:"attributes,omitempty"`
	// Secret has the credential of an attachment.
	Secret *Secret `json:"secret,omitempty"`
}

// Secret names a Secret and the keys of its data: never a value.
type Secret struct {
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	Keys      []string `json:"keys"`
}

// Module executes the Capacities of some kinds through one engine.
type Module interface {
	Describe() Description
	// CheckOffering says all that the module cannot do with an offering of a configuration: with its settings,
	// or with what one of its placements says of this engine.
	CheckOffering(capacity.Offering, []capacity.Placement) []error
	// File is the path of the file of a Capacity in the repository, from its kind, its name, its format
	// and its placement alone.
	File(Order) string
	// Render is the content of that file: the same bytes for the same Capacity, always.
	Render(Order) ([]byte, error)
	// Parse completes at, which has what the path says, with what the content says. When two formats have
	// one path, the content says which it is. It refuses a file that Render would not have written.
	Parse(at Order, content []byte) (Order, error)
	// Connection is what the Capacity is used with once it is ready, or nil. Nothing is read for it.
	Connection(Order) *Connection
	// Observe reads the execution, then the resources: an execution that ends in between is not taken
	// for a drift. It fails when GitLab did not answer. An engine that did not answer is evidence.
	Observe(context.Context, Look) (Evidence, error)
}

// Commits is what a module asks of the history of main.
type Commits interface {
	// Contains says whether a commit has another one behind it. It fails with
	// gitlab.ErrUnknownCommit when GitLab does not have the commit.
	Contains(ctx context.Context, commit, ancestor string) (bool, error)
}

// Objects is what a module asks of Kubernetes.
type Objects interface {
	// Get reads the object at an API path, and returns false when it does not exist.
	Get(ctx context.Context, path string, into any) (bool, error)
}

// Marshal is the content of a file: JSON that a person can review.
func Marshal(file any) ([]byte, error) {
	content, err := json.MarshalIndent(file, "", "  ")
	return append(content, '\n'), err
}

// ReadBack completes at, which has what a file of its format says besides, with the owner and the parameters
// that a module found in the content. It fails when the module would not have written this file for them.
func ReadBack(m Module, at Order, content []byte, owner string, p capacity.Parameters) (Order, error) {
	if !capacity.ValidAgent(owner) {
		return Order{}, errors.New("no valid owner")
	}
	if err := at.Kind.Fits(p); err != nil {
		return Order{}, err
	}
	at.Owner, at.Parameters = owner, p
	want, err := m.Render(at)
	if err != nil {
		return Order{}, err
	}
	if !sameJSON(want, content) {
		return Order{}, errors.New("not a file a2p writes")
	}
	return at, nil
}

func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	// Marshal sorts the keys.
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return bytes.Equal(p, q)
}

// Sight reads the objects of one Look.
type Sight struct {
	Look
	silent error // of Kubernetes, once it did not answer
}

// NewSight reads for a Look.
func NewSight(l Look) *Sight { return &Sight{Look: l} }

// Get reads an object from Kubernetes, unless that did not answer for this Look already: each such
// call can take 10 seconds, in which others wait to be observed.
func (s *Sight) Get(ctx context.Context, path string, into any) (bool, error) {
	if s.silent != nil {
		return false, s.silent
	}
	ok, err := s.Cluster.Get(ctx, path, into)
	if errors.Is(err, upstream.ErrUnavailable) {
		s.silent = err
	}
	return ok, err
}

// Resource reads one resource. matches is asked only when main wants the resource: whatever is left
// after a release differs from what main asks for.
func (s *Sight) Resource(ctx context.Context, kind, name, path string, into any, matches func() bool) capacity.Resource {
	resource := capacity.Resource{Kind: kind, Name: name, State: capacity.Different, Health: capacity.Working}
	ok, err := s.Get(ctx, path, into)
	switch {
	case err != nil:
		s.Log.Warn("kubernetes", "placement", s.Placement.Name, "error", err.Error())
		resource.State, resource.Err, resource.Message = capacity.Unread, err, "Kubernetes refused the server's request."
		if errors.Is(err, upstream.ErrUnavailable) {
			resource.Message = "Kubernetes did not answer."
		}
	case !ok:
		resource.State = capacity.Absent
	case s.OnMain && matches():
		resource.State = capacity.Matching
	}
	return resource
}
