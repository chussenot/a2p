package terraform

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
)

// Document is what a job says of one Capacity after it applied, removed or only looked at it (ADR-0020). It
// holds no attribute of a resource, no secret and no detail of an error: people and other agents of the
// project of requests can read it.
type Document struct {
	Schema int `json:"schema"` // 1
	// UID names the document: a name can have had several Capacities.
	UID       string `json:"uid"`
	Capacity  string `json:"capacity"`
	Module    string `json:"module"`
	Placement string `json:"placement"`
	Revision  string `json:"revision"` // the commit of main whose file was read
	Action    string `json:"action"`   // apply, finish or refresh
	Outcome   string `json:"outcome"`  // succeeded or failed
	// Ended says that nothing of the Capacity is left and nothing will come. Only this proves a release.
	Ended     bool               `json:"ended"`
	BeganAt   time.Time          `json:"began_at"`
	EndedAt   time.Time          `json:"ended_at"`
	Resources []DocumentResource `json:"resources"`
	Message   string             `json:"message"` // the summary of the first error
}

// DocumentResource is one resource, by its address in the root module.
type DocumentResource struct {
	Type   string                 `json:"type"`
	Name   string                 `json:"name"`
	State  capacity.ResourceState `json:"state"`
	Health string                 `json:"health"` // working, pending or broken, by the provider's word; empty for an absent one
}

const (
	documentSchema = 1
	// MaxDocument is the most bytes of a document that is read.
	MaxDocument = 64 << 10
	// MaxMessage is the most characters of its message.
	MaxMessage = 300
)

var (
	documentUID      = regexp.MustCompile(`^cap-[0-9a-f]{32}$`)
	documentRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)
	documentAddress  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,127}$`)
	healths          = map[string]capacity.Health{"working": capacity.Working, "pending": capacity.Pending, "broken": capacity.Broken}
)

// ReadDocument refuses whatever this version does not understand whole: nothing can be concluded from a part.
func ReadDocument(content []byte) (d Document, err error) {
	if len(content) > MaxDocument {
		return d, fmt.Errorf("a document of %d bytes, more than %d", len(content), MaxDocument)
	}
	if err := capacity.DecodeStrict(content, &d); err != nil {
		return Document{}, err
	}
	if err := d.check(); err != nil {
		return Document{}, err
	}
	return d, nil
}

func (d Document) check() error {
	kind, _ := capacity.ParseID(d.Capacity)
	switch {
	case d.Schema != documentSchema:
		return fmt.Errorf("the document has schema %d, and this a2p knows %d", d.Schema, documentSchema)
	case !documentUID.MatchString(d.UID) || kind == nil || d.Module != "terraform" || d.Placement == "":
		return errors.New("the document does not say which Capacity it is about")
	case !documentRevision.MatchString(d.Revision):
		return errors.New("the document does not say which commit was read")
	case d.Action != "apply" && d.Action != "finish" && d.Action != "refresh" || d.Outcome != "succeeded" && d.Outcome != "failed":
		return errors.New("the document does not say what was done")
	case d.BeganAt.IsZero() || d.EndedAt.Before(d.BeganAt):
		return errors.New("the document does not say when")
	case len([]rune(d.Message)) > MaxMessage:
		return errors.New("the message is too long to be a summary")
	}
	for _, r := range d.Resources {
		_, said := healths[r.Health]
		switch {
		case !documentAddress.MatchString(r.Type) || !documentAddress.MatchString(r.Name):
			return errors.New("a resource has no address")
		case r.State != capacity.Matching && r.State != capacity.Different && r.State != capacity.Absent:
			return fmt.Errorf("a resource is %q", r.State)
		case said == (r.State == capacity.Absent):
			return fmt.Errorf("a resource that is %s has the health %q", r.State, r.Health)
		case d.Ended && r.State != capacity.Absent:
			return errors.New("the document says that the Capacity has ended, and names a resource that exists")
		}
	}
	if d.Ended && d.Outcome != "succeeded" {
		return errors.New("the document says that the Capacity has ended by an execution that failed")
	}
	return nil
}
