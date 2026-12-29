package runplanetest

import (
	"encoding/json"
	"path"
	"reflect"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// Kind is a kind with its module, for a test that needs the files of its Capacities in one format, and in one
// placement when that is not the first.
type Kind struct {
	*capacity.Kind
	Module    runplane.Module
	Format    int
	Placement string
	Cloud     string // the provider of the placement, when that is not the cluster
	UID       string
	Settings  *capacity.Settings
}

// Of is this kind, which the module executes, in its first format.
func Of(m runplane.Module, kind string) Kind {
	return Kind{Kind: capacity.Lookup(kind), Module: m, Format: 1, Placement: capacity.Local}
}

// Order is what the control plane knows of a Capacity when it has the path of its file only.
func (k Kind) Order(name string) runplane.Order {
	p := capacity.Placement{Name: k.Placement, Provider: "kubernetes"}
	if k.Cloud != "" {
		p.Provider, p.Account, p.Region = k.Cloud, "123456789012", "eu-west-1"
	}
	return runplane.Order{Kind: k.Kind, Name: name, Format: k.Format, Placement: p}
}

// Whole is what it knows when it writes the file.
func (k Kind) Whole(name, owner string, p capacity.Parameters) runplane.Order {
	o := k.Order(name)
	o.UID, o.Owner, o.Parameters, o.Settings = k.UID, owner, p, k.Settings
	return o
}

// Path is the file of a Capacity.
func (k Kind) Path(name string) string { return k.Module.File(k.Order(name)) }

// Directory has the files of the kind.
func (k Kind) Directory() string { return path.Dir(k.Path("x")) }

// Render is the content of the file of a Capacity.
func (k Kind) Render(name, owner string, p capacity.Parameters) ([]byte, error) {
	return k.Module.Render(k.Whole(name, owner, p))
}

// Parse reads that content back.
func (k Kind) Parse(name string, content []byte) (owner string, p capacity.Parameters, err error) {
	o, err := k.Module.Parse(k.Order(name), content)
	return o.Owner, o.Parameters, err
}

// Connection is what a Capacity is used with.
func (k Kind) Connection(name string, p capacity.Parameters) *runplane.Connection {
	return k.Module.Connection(k.Whole(name, "", p))
}

// SameJSON compares what two texts say.
func SameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
