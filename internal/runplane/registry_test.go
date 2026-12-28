package runplane_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
)

// fake is a module that has nothing but a description and paths.
type fake struct {
	runplane.Module
	name, directory string
	contract        int
	kinds           []string
}

func (f fake) Describe() runplane.Description {
	return runplane.Description{Name: f.name, Contract: f.contract, Engine: f.name, Applied: "a", Available: "b", Kinds: f.kinds}
}

func (f fake) File(o runplane.Order) string {
	return f.directory + o.Kind.Name + "/" + o.Name + ".json"
}

type atTheRoot struct{ fake }

func (atTheRoot) File(o runplane.Order) string { return o.Name + ".json" }

// The faults of a registry are all said at once, each on a line, in the same order every time.
func TestRegistryFaults(t *testing.T) {
	kinds := []*capacity.Kind{{Name: "one"}, {Name: "two"}, {Name: "three"}}
	const current = runplane.Contract
	for name, tt := range map[string]struct {
		modules []runplane.Module
		want    []string
	}{
		"whole": {modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two"}}, fake{name: "b", contract: current, kinds: []string{"three"}}}},
		"none":  {want: []string{"one has no module", "two has no module", "three has no module"}},
		"a kind without a module": {
			modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two"}}},
			want:    []string{"three has no module"},
		},
		"two faults": {
			modules: []runplane.Module{
				fake{name: "a", contract: current, kinds: []string{"one", "two", "three"}},
				fake{name: "b", contract: current + 1, kinds: []string{"two"}},
			},
			want: []string{"the module b was written for version 2 of the contract of modules, and this is 1", "two has two modules: a and b"},
		},
		"the same name": {
			modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two"}}, fake{name: "a", contract: current, kinds: []string{"three"}}},
			want:    []string{"two modules are called a"},
		},
		"no such kind": {
			modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two", "three", "four"}}},
			want:    []string{"the module a names four, which is no kind"},
		},
		"one directory in another": {
			modules: []runplane.Module{
				fake{name: "a", contract: current, directory: "files/", kinds: []string{"one", "two"}},
				fake{name: "b", contract: current, directory: "files/one/", kinds: []string{"three"}},
			},
			want: []string{"the files of three are in files/one/three, and those of one in files/one"},
		},
		"no directory": {
			modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two"}}, atTheRoot{fake{name: "b", contract: current, kinds: []string{"three"}}}},
			want:    []string{"the files of three are in the root of the repository"},
		},
	} {
		r, err := runplane.NewRegistry(kinds, tt.modules...)
		if got := strings.Split(message(err), "\n"); !slices.Equal(got, strings.Split(strings.Join(tt.want, "\n"), "\n")) {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
		if err == nil && (r.For("one") == nil || r.For("four") != nil || r.Directory(kinds[1]) != "two") {
			t.Errorf("%s: the module of one is %v, that of four %v", name, r.For("one"), r.For("four"))
		}
	}
	r, _ := runplane.NewRegistry(kinds, fake{name: "a", contract: current, kinds: []string{"one", "two", "three"}})
	if applied, available := r.Sources("one"); applied != "a" || available != "b" {
		t.Errorf("the sources of one: %s, %s", applied, available)
	}
	if applied, available := r.Sources("four"); applied != "" || available != "" {
		t.Errorf("the sources of no kind: %s, %s", applied, available)
	}
}

func message(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
