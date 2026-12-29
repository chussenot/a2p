package runplane

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/chussenot/a2p/internal/capacity"
)

// Registry has the modules, and what can be made with them and where.
type Registry struct {
	*capacity.Offers
	kinds, names map[string]Module
}

// NewRegistry gives each kind its module, and checks what a configuration declares beside what the code
// offers. It fails with every fault at once, each on a line: the program must not start with one.
func NewRegistry(kinds []*capacity.Kind, placements []capacity.Placement, declared []capacity.Offering, modules ...Module) (*Registry, error) {
	r := &Registry{kinds: map[string]Module{}, names: map[string]Module{}}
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
	for _, k := range kinds {
		if r.kinds[k.Name] == nil && !k.Declared {
			fail("%s has no module", k.Name)
		}
	}
	var err error
	if r.Offers, err = capacity.NewOffers(func(kind string) string { return r.Describe(kind).Name }, placements, declared); err != nil {
		faults = append(faults, err)
	}
	for _, o := range r.Offerings {
		if m := r.names[o.Module]; m != nil && r.kinds[o.Kind] == nil { // the first one that a configuration declares
			r.kinds[o.Kind] = m
		}
	}
	for _, p := range placements {
		for _, name := range slices.Sorted(maps.Keys(p.Modules)) {
			if r.names[name] == nil {
				fail("placement %q: %q is neither a member of a placement nor a module", p.Name, name)
			}
		}
	}
	for _, o := range r.Offerings {
		if !o.Declared {
			continue
		}
		for _, err := range r.fits(o) {
			fail("%s: %w", o, err)
		}
	}
	faults = append(faults, r.overlaps(kinds)...)
	return r, errors.Join(faults...)
}

// fits says why the module of an offering cannot make it in all its placements.
func (r *Registry) fits(o capacity.Offering) []error {
	m := r.names[o.Module]
	if m == nil {
		return []error{fmt.Errorf("there is no module %q", o.Module)}
	}
	var places []capacity.Placement
	for _, name := range o.Placements {
		p, ok := r.Placements[name]
		if !ok {
			continue // that is a fault of its own
		}
		if !serves(m, o.Kind, p) {
			return []error{fmt.Errorf("the module %s cannot make the kind %s in %s, a placement of the provider %s", o.Module, o.Kind, name, p.Provider)}
		}
		places = append(places, p)
	}
	return m.CheckOffering(o, places)
}

// serves says whether a module can make a kind in a placement. In the first format every kind is made in
// Local alone.
func serves(m Module, kind string, p capacity.Placement) bool {
	d := m.Describe()
	return d.Format > 1 && slices.Contains(d.Providers[kind], p.Provider)
}

// overlaps are the directories that two kinds, modules or placements would share.
func (r *Registry) overlaps(kinds []*capacity.Kind) (faults []error) {
	type taken struct {
		kind string
		Directory
	}
	var before []taken
	for _, k := range kinds {
		for _, own := range r.Directories(k) {
			if own.Path == "." {
				faults = append(faults, fmt.Errorf("the files of %s are in the root of the repository", k.Name))
				continue
			}
			for _, d := range before {
				same := d.kind == k.Name && d.Module == own.Module && d.Placement == own.Placement
				if !same && (strings.HasPrefix(own.Path+"/", d.Path+"/") || strings.HasPrefix(d.Path+"/", own.Path+"/")) {
					faults = append(faults, fmt.Errorf("the files of %s by the module %s in %s are in %s, and those of %s by %s in %s are in %s",
						k.Name, own.Module, own.Placement, own.Path, d.kind, d.Module, d.Placement, d.Path))
				}
			}
			before = append(before, taken{k.Name, own})
		}
	}
	return faults
}

// For is the module that makes what the code offers of a kind, else what a configuration does, and nil when
// nobody offers it.
func (r *Registry) For(kind string) Module { return r.kinds[kind] }

// Named is the module of this name, or nil: that of a Capacity that exists.
func (r *Registry) Named(module string) Module { return r.names[module] }

// Way is how a new Capacity is made by an offering in a placement. What the code offers has the files that
// it always had.
func (r *Registry) Way(o capacity.Offering, placement string) capacity.Way {
	w := capacity.Way{Module: o.Module, Format: 1, Placement: placement}
	if o.Declared {
		w.Format = r.Named(o.Module).Describe().Format
	}
	return w
}

// Ways are those in which this program can make and read a Capacity.
func (r *Registry) Ways() capacity.Ways {
	w := capacity.Ways{Formats: map[string]int{}, Placements: map[string]capacity.Place{}}
	for name, p := range r.Placements {
		w.Placements[name] = p.Place()
	}
	for name, m := range r.names {
		w.Formats[name] = m.Describe().Format
	}
	return w
}

// Reads says whether the Capacity that was made in this way can be read. A newer a2p can have made one that
// cannot, or one with another configuration.
func (r *Registry) Reads(w capacity.Way) bool {
	_, placed := r.Placements[w.Placement]
	return placed && r.has(w)
}

// Makes says whether a Capacity of the kind can have been made in this way.
func (r *Registry) Makes(k *capacity.Kind, w capacity.Way) bool {
	if w.Format == 1 { // which only what the code offers has
		return !k.Declared && w.Placement == capacity.Local && r.Describe(k.Name).Name == w.Module
	}
	m := r.Named(w.Module)
	return m != nil && serves(m, k.Name, r.Placements[w.Placement])
}

// has says whether a module has the format. The placement does not matter for what a module says of itself,
// and an administrator's command does not know those of the configuration.
func (r *Registry) has(w capacity.Way) bool {
	m := r.Named(w.Module)
	return m != nil && w.Format <= m.Describe().Format
}

// Order is what every question about a Capacity that was made in this way begins with.
func (r *Registry) Order(k *capacity.Kind, name string, w capacity.Way) Order {
	p := r.Placements[w.Placement]
	p.Name, p.Modules = w.Placement, nil
	return Order{Kind: k, Name: name, Format: w.Format, Placement: p}
}

// Directory has the files of a kind that one module makes in one placement, in this format or in an older one
// with the same place.
type Directory struct {
	Path string
	capacity.Way
}

// Directories are all that can have files of a kind.
func (r *Registry) Directories(k *capacity.Kind) (all []Directory) {
	for _, module := range slices.Sorted(maps.Keys(r.names)) {
		m := r.names[module]
		for format := 1; format <= m.Describe().Format; format++ {
			for _, placement := range slices.Sorted(maps.Keys(r.Placements)) {
				way := capacity.Way{Module: module, Format: format, Placement: placement}
				if !r.Makes(k, way) {
					continue
				}
				own := Directory{path.Dir(m.File(r.Order(k, "x", way))), way}
				if i := slices.IndexFunc(all, func(d Directory) bool {
					return d.Path == own.Path && d.Module == module && d.Placement == placement
				}); i >= 0 {
					all[i].Format = format
				} else {
					all = append(all, own)
				}
			}
		}
	}
	return all
}

// Describe is what the module of a kind says of itself, and nothing when nobody offers such a kind.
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
	if !r.has(w) {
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

// Connection is what a Capacity that was made in this way is used with, and nil when its format cannot be
// read. The order lacks the format and the placement only.
func (r *Registry) Connection(w capacity.Way, o Order) *Connection {
	if !r.has(w) {
		return nil
	}
	made := r.Order(o.Kind, o.Name, w)
	o.Format, o.Placement = made.Format, made.Placement
	return r.Named(w.Module).Connection(o)
}
