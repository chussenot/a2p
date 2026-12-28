package runplane

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// Registry has the modules, and the one that makes the new Capacities of each kind.
type Registry struct{ kinds, names map[string]Module }

// NewRegistry gives each kind its module. It fails with every fault at once, each on a line: the
// program that has such modules must not start.
func NewRegistry(kinds []*capacity.Kind, modules ...Module) (*Registry, error) {
	r := &Registry{map[string]Module{}, map[string]Module{}}
	var faults []error
	fail := func(format string, args ...any) { faults = append(faults, fmt.Errorf(format, args...)) }

	exists := map[string]bool{}
	for _, k := range kinds {
		exists[k.Name] = true
	}
	for _, m := range modules {
		d := m.Describe()
		if r.names[d.Name] != nil {
			fail("two modules are called %s", d.Name)
		}
		r.names[d.Name] = m
		if d.Contract != Contract {
			fail("the module %s was written for version %d of the contract of modules, and this is %d", d.Name, d.Contract, Contract)
		}
		if d.Format < 1 {
			fail("the module %s has no format", d.Name)
		}
		for _, kind := range d.Kinds {
			if other := r.kinds[kind]; other != nil {
				fail("%s has two modules: %s and %s", kind, other.Describe().Name, d.Name)
			}
			if r.kinds[kind] = m; !exists[kind] {
				fail("the module %s names %s, which is no kind", d.Name, kind)
			}
		}
	}
	type taken struct{ kind, directory string }
	var directories []taken
	for _, k := range kinds {
		if r.kinds[k.Name] == nil {
			fail("%s has no module", k.Name)
			continue
		}
		for _, own := range r.Directories(k) {
			if own.Path == "." {
				fail("the files of %s are in the root of the repository", k.Name)
				continue
			}
			for _, d := range directories {
				if d.kind != k.Name && (strings.HasPrefix(own.Path+"/", d.directory+"/") || strings.HasPrefix(d.directory+"/", own.Path+"/")) {
					fail("the files of %s are in %s, and those of %s in %s", k.Name, own.Path, d.kind, d.directory)
				}
			}
			directories = append(directories, taken{k.Name, own.Path})
		}
	}
	return r, errors.Join(faults...)
}

// For is the module that makes the new Capacities of a kind, and nil when there is no such kind.
func (r *Registry) For(kind string) Module { return r.kinds[kind] }

// Named is the module of this name, or nil: that of a Capacity that exists.
func (r *Registry) Named(module string) Module { return r.names[module] }

// Way is how a new Capacity of a kind is made. A module gets a second format with something that needs
// it, and that says when.
func (r *Registry) Way(kind string) capacity.Way {
	return capacity.Way{Module: r.For(kind).Describe().Name, Format: 1}
}

// Formats has the newest format of each module.
func (r *Registry) Formats() map[string]int {
	formats := map[string]int{}
	for name, m := range r.names {
		formats[name] = m.Describe().Format
	}
	return formats
}

// Reads says whether a Capacity that was made in this way can be read. A newer a2p can have made one that
// cannot.
func (r *Registry) Reads(w capacity.Way) bool { return w.Format <= r.Formats()[w.Module] }

// Directory has the files of a kind that have this format, or an older one with the same place.
type Directory struct {
	Path   string
	Format int
}

// Directories are all that can have files of a kind.
func (r *Registry) Directories(k *capacity.Kind) (all []Directory) {
	m := r.For(k.Name)
	for format := 1; format <= m.Describe().Format; format++ {
		at := path.Dir(m.File(Order{Kind: k, Name: "x", Format: format}))
		if i := slices.IndexFunc(all, func(d Directory) bool { return d.Path == at }); i >= 0 {
			all[i].Format = format
		} else {
			all = append(all, Directory{at, format})
		}
	}
	return all
}

// Describe is what the module of a kind says of itself, and nothing when there is no such kind.
func (r *Registry) Describe(kind string) Description {
	m := r.For(kind)
	if m == nil {
		return Description{}
	}
	return m.Describe()
}

// Sources are those of the conditions Applied and Available of a Capacity that was made in this way. When
// it cannot be read, all that is known of it is what GitLab says of its requests.
func (r *Registry) Sources(w capacity.Way) (applied, available string, readable bool) {
	if !r.Reads(w) {
		return "gitlab", "gitlab", false
	}
	d := r.Named(w.Module).Describe()
	return d.Applied, d.Available, true
}

// Engine is what agents read as the provisioner of a Capacity. That of a module that only a newer a2p has
// is taken to be called like it, as all of them are.
func (r *Registry) Engine(module string) string {
	if m := r.Named(module); m != nil {
		return m.Describe().Engine
	}
	return module
}

// Connection is where a Capacity of this module is used from, and nil when its format cannot be read.
func (r *Registry) Connection(module string, o Order) any {
	if !r.Reads(capacity.Way{Module: module, Format: o.Format}) {
		return nil
	}
	return r.Named(module).Connection(o)
}
