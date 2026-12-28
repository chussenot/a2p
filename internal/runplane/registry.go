package runplane

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// Registry has the module of each kind.
type Registry struct{ modules map[string]Module }

// NewRegistry gives each kind its module. It fails with every fault at once, each on a line: the
// program that has such modules must not start.
func NewRegistry(kinds []*capacity.Kind, modules ...Module) (*Registry, error) {
	r := &Registry{map[string]Module{}}
	var faults []error
	fail := func(format string, args ...any) { faults = append(faults, fmt.Errorf(format, args...)) }

	exists, names := map[string]bool{}, map[string]bool{}
	for _, k := range kinds {
		exists[k.Name] = true
	}
	for _, m := range modules {
		d := m.Describe()
		if names[d.Name] {
			fail("two modules are called %s", d.Name)
		}
		names[d.Name] = true
		if d.Contract != Contract {
			fail("the module %s was written for version %d of the contract of modules, and this is %d", d.Name, d.Contract, Contract)
		}
		for _, kind := range d.Kinds {
			if other := r.modules[kind]; other != nil {
				fail("%s has two modules: %s and %s", kind, other.Describe().Name, d.Name)
			}
			if r.modules[kind] = m; !exists[kind] {
				fail("the module %s names %s, which is no kind", d.Name, kind)
			}
		}
	}
	directories := map[string]string{}
	for _, k := range kinds {
		if r.modules[k.Name] == nil {
			fail("%s has no module", k.Name)
			continue
		}
		own := r.Directory(k)
		if own == "." {
			fail("the files of %s are in the root of the repository", k.Name)
			continue
		}
		for _, other := range kinds { // in their order, for the same message every time
			if d := directories[other.Name]; d != "" && (strings.HasPrefix(own+"/", d+"/") || strings.HasPrefix(d+"/", own+"/")) {
				fail("the files of %s are in %s, and those of %s in %s", k.Name, own, other.Name, d)
			}
		}
		directories[k.Name] = own
	}
	return r, errors.Join(faults...)
}

// For is the module of a kind, and nil when there is no such kind.
func (r *Registry) For(kind string) Module { return r.modules[kind] }

// File is the path of the file of a Capacity.
func (r *Registry) File(k *capacity.Kind, name string) string {
	return r.For(k.Name).File(Order{Kind: k, Name: name})
}

// Directory has the files of a kind.
func (r *Registry) Directory(k *capacity.Kind) string { return path.Dir(r.File(k, "x")) }

// Describe is what the module of a kind says of itself, and nothing when there is no such kind.
func (r *Registry) Describe(kind string) Description {
	m := r.For(kind)
	if m == nil {
		return Description{}
	}
	return m.Describe()
}

// Sources are those of the conditions Applied and Available of a kind.
func (r *Registry) Sources(kind string) (applied, available string) {
	d := r.Describe(kind)
	return d.Applied, d.Available
}

// Connection is where a Capacity is used from.
func (r *Registry) Connection(o Order) any { return r.For(o.Kind.Name).Connection(o) }
