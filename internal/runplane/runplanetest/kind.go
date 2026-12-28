package runplanetest

import (
	"encoding/json"
	"path"
	"reflect"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// Kind is a kind with its module, for a test that needs the files of its Capacities in one format.
type Kind struct {
	*capacity.Kind
	Module runplane.Module
	Format int
}

// Of is this kind, which the module executes, in its first format.
func Of(m runplane.Module, kind string) Kind { return Kind{capacity.Lookup(kind), m, 1} }

// Path is the file of a Capacity.
func (k Kind) Path(name string) string {
	return k.Module.File(runplane.Order{Kind: k.Kind, Name: name, Format: k.Format})
}

// Directory has the files of the kind.
func (k Kind) Directory() string { return path.Dir(k.Path("x")) }

// Render is the content of the file of a Capacity.
func (k Kind) Render(name, owner string, p capacity.Parameters) ([]byte, error) {
	return k.Module.Render(runplane.Order{Kind: k.Kind, Name: name, Format: k.Format, Owner: owner, Parameters: p})
}

// Parse reads that content back.
func (k Kind) Parse(name string, content []byte) (owner string, p capacity.Parameters, err error) {
	o, err := k.Module.Parse(runplane.Order{Kind: k.Kind, Name: name, Format: k.Format}, content)
	return o.Owner, o.Parameters, err
}

// Connection is where a Capacity is used from.
func (k Kind) Connection(name string, p capacity.Parameters) any {
	return k.Module.Connection(runplane.Order{Kind: k.Kind, Name: name, Format: k.Format, Parameters: p})
}

// SameJSON compares what two texts say.
func SameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
