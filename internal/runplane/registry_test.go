package runplane_test

import (
	"fmt"
	"maps"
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
	older           int // formats before the newest
	kinds           []string
}

func (f fake) Describe() runplane.Description {
	return runplane.Description{Name: f.name, Contract: f.contract, Engine: f.name, Applied: "a", Available: "b", Kinds: f.kinds, Format: 1 + f.older}
}

func (f fake) File(o runplane.Order) string {
	if o.Format > 1 {
		return fmt.Sprintf("format%d/%s/%s.json", o.Format, o.Kind.Name, o.Name)
	}
	return f.directory + o.Kind.Name + "/" + o.Name + ".json"
}

func (f fake) Connection(runplane.Order) any { return f.name }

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
		"no format": {
			modules: []runplane.Module{fake{name: "a", contract: current, older: -1, kinds: []string{"one", "two", "three"}}},
			want:    []string{"the module a has no format"},
		},
		"a former format in the directory of another kind": {
			modules: []runplane.Module{
				fake{name: "a", contract: current, older: 1, kinds: []string{"one", "two"}},
				fake{name: "b", contract: current, directory: "format2/one/", kinds: []string{"three"}},
			},
			want: []string{"the files of three are in format2/one/three, and those of one in format2/one"},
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
		if err == nil && (r.For("one") == nil || r.For("four") != nil || r.Directories(kinds[1])[0] != (runplane.Directory{Path: "two", Format: 1})) {
			t.Errorf("%s: the module of one is %v, that of four %v", name, r.For("one"), r.For("four"))
		}
	}
}

// What a registry says of the ways in which Capacities were made, by this program or by a newer one.
func TestWays(t *testing.T) {
	kinds := []*capacity.Kind{{Name: "one"}, {Name: "two"}}
	r, err := runplane.NewRegistry(kinds, fake{name: "a", contract: runplane.Contract, older: 2, kinds: []string{"one"}}, fake{name: "b", contract: runplane.Contract, kinds: []string{"two"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Way("one"); got != (capacity.Way{Module: "a", Format: 1}) {
		t.Errorf("a new one is made by %v", got)
	}
	if got := r.Formats(); !maps.Equal(got, map[string]int{"a": 3, "b": 1}) {
		t.Errorf("the formats are %v", got)
	}
	if got := r.Directories(kinds[0]); !slices.Equal(got, []runplane.Directory{{Path: "one", Format: 1}, {Path: "format2/one", Format: 2}, {Path: "format3/one", Format: 3}}) {
		t.Errorf("the directories are %v", got)
	}
	for way, want := range map[capacity.Way]string{
		{Module: "a", Format: 1}: "true a a b a",
		{Module: "a", Format: 3}: "true a a b a",
		{Module: "a", Format: 4}: "false a gitlab gitlab <nil>",
		{Module: "b", Format: 2}: "false b gitlab gitlab <nil>",
		{Module: "c", Format: 1}: "false c gitlab gitlab <nil>",
	} {
		applied, available, readable := r.Sources(way)
		connection := r.Connection(way.Module, runplane.Order{Kind: kinds[0], Name: "x", Format: way.Format})
		if got := fmt.Sprint(readable, " ", r.Engine(way.Module), " ", applied, " ", available, " ", connection); got != want {
			t.Errorf("%v: %q, want %q", way, got, want)
		}
	}
}

func message(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
