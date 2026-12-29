package runplane_test

import (
	"encoding/json/jsontext"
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
	providers       map[string][]string
}

func (f fake) Describe() runplane.Description {
	return runplane.Description{Name: f.name, Contract: f.contract, Engine: f.name, Applied: "a", Available: "b", Kinds: f.kinds, Providers: f.providers, Format: 1 + f.older}
}

func (f fake) File(o runplane.Order) string {
	if o.Format > 1 {
		return fmt.Sprintf("format%d/%s%s/%s.json", o.Format, map[bool]string{true: "", false: o.Placement.Name + "/"}[o.Placement.Name == capacity.Local], o.Kind.Name, o.Name)
	}
	return f.directory + o.Kind.Name + "/" + o.Name + ".json"
}

func (f fake) Connection(runplane.Order) *runplane.Connection {
	return &runplane.Connection{Interface: f.name}
}

func (f fake) CheckOffering(o capacity.Offering, places []capacity.Placement) []error {
	if o.Settings["size"] == nil {
		return []error{fmt.Errorf("size is missing, for %d placements", len(places))}
	}
	return nil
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
			want: []string{"the module b was written for version 5 of the contract of modules, and this is 4", "two has two modules: a and b"},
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
			want: []string{"the files of three by the module b in local are in files/one/three, and those of one by a in local are in files/one"},
		},
		"no format": {
			modules: []runplane.Module{fake{name: "a", contract: current, older: -1, kinds: []string{"one", "two", "three"}}},
			want:    []string{"the module a has no format"},
		},
		"a former format in the directory of another kind": {
			modules: []runplane.Module{
				fake{name: "a", contract: current, older: 1, kinds: []string{"one", "two"}, providers: map[string][]string{"one": {"kubernetes"}}},
				fake{name: "b", contract: current, directory: "format2/one/", kinds: []string{"three"}},
			},
			want: []string{"the files of three by the module b in local are in format2/one/three, and those of one by a in local are in format2/one"},
		},
		"no directory": {
			modules: []runplane.Module{fake{name: "a", contract: current, kinds: []string{"one", "two"}}, atTheRoot{fake{name: "b", contract: current, kinds: []string{"three"}}}},
			want:    []string{"the files of three are in the root of the repository"},
		},
	} {
		r, err := runplane.NewRegistry(kinds, nil, nil, tt.modules...)
		if got := strings.Split(message(err), "\n"); !slices.Equal(got, strings.Split(strings.Join(tt.want, "\n"), "\n")) {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
		if err == nil && (r.For("one") == nil || r.For("four") != nil || r.Directories(kinds[1])[0] != (runplane.Directory{Path: "two", Way: capacity.Way{Module: "a", Format: 1, Placement: "local"}})) {
			t.Errorf("%s: the module of one is %v, that of four %v", name, r.For("one"), r.For("four"))
		}
	}
}

// What a registry says of the ways in which Capacities were made, by this program or by a newer one.
func TestWays(t *testing.T) {
	kinds := []*capacity.Kind{{Name: "one"}, {Name: "two"}}
	local := capacity.Placement{Name: "local", Provider: "kubernetes", Environment: "test"}
	other := capacity.Placement{Name: "other", Provider: "kubernetes", Environment: "test"}
	cloud := capacity.Placement{Name: "cloud", Provider: "aws", Account: "123456789012", Region: "eu-west-1", Residency: "eu", Environment: "test"}
	made := map[string][]string{"one": {"kubernetes"}}
	r, err := runplane.NewRegistry(kinds, []capacity.Placement{local, other, cloud}, nil, fake{name: "a", contract: runplane.Contract, older: 2, kinds: []string{"one"}, providers: made}, fake{name: "b", contract: runplane.Contract, kinds: []string{"two"}})
	if err != nil {
		t.Fatal(err)
	}
	for declared, format := range map[bool]int{false: 1, true: 3} {
		if got := r.Way(capacity.Offering{Module: "a", Declared: declared}, "other"); got != (capacity.Way{Module: "a", Format: format, Placement: "other"}) {
			t.Errorf("a new one, declared %v, is made by %v", declared, got)
		}
	}
	if got := r.Ways(); !maps.Equal(got.Formats, map[string]int{"a": 3, "b": 1}) || !maps.Equal(got.Placements, map[string]capacity.Place{"cloud": cloud.Place(), "local": local.Place(), "other": other.Place()}) {
		t.Errorf("it can read %v", got)
	}
	for way, want := range map[capacity.Way]bool{
		{Module: "a", Format: 3, Placement: "other"}: true,
		{Module: "a", Format: 4, Placement: "other"}: false,
		{Module: "a", Format: 3, Placement: "later"}: false,
		{Module: "c", Format: 1, Placement: "local"}: false,
	} {
		if r.Reads(way) != want {
			t.Errorf("it reads %v: %v", way, !want)
		}
	}
	if o := r.Order(kinds[0], "x", capacity.Way{Module: "a", Format: 3, Placement: "cloud"}); o.Placement.Account != cloud.Account || o.Format != 3 || o.Name != "x" {
		t.Errorf("an order is %+v", o)
	}
	if got := r.Directories(kinds[0]); !slices.Equal(got, []runplane.Directory{
		{Path: "one", Way: capacity.Way{Module: "a", Format: 1, Placement: "local"}},
		{Path: "format2/one", Way: capacity.Way{Module: "a", Format: 2, Placement: "local"}}, {Path: "format2/other/one", Way: capacity.Way{Module: "a", Format: 2, Placement: "other"}},
		{Path: "format3/one", Way: capacity.Way{Module: "a", Format: 3, Placement: "local"}}, {Path: "format3/other/one", Way: capacity.Way{Module: "a", Format: 3, Placement: "other"}},
	}) {
		t.Errorf("the directories are %v", got)
	}
	for way, want := range map[capacity.Way]string{
		{Module: "a", Format: 1}: "true a a b true",
		{Module: "a", Format: 3}: "true a a b true",
		{Module: "a", Format: 4}: "false a gitlab gitlab false",
		{Module: "b", Format: 2}: "false b gitlab gitlab false",
		{Module: "c", Format: 1}: "false c gitlab gitlab false",
	} {
		applied, available, readable := r.Sources(way)
		connection := r.Connection(way, runplane.Order{Kind: kinds[0], Name: "x"})
		if got := fmt.Sprint(readable, " ", r.Engine(way.Module), " ", applied, " ", available, " ", connection != nil); got != want {
			t.Errorf("%v: %q, want %q", way, got, want)
		}
	}
}

// A configuration is checked against what its modules can do: every fault is stated with the others.
func TestDeclared(t *testing.T) {
	b := capacity.Placement{Name: "b", Provider: "kubernetes", Environment: "test"}
	cloud := capacity.Placement{Name: "cloud", Provider: "aws", Account: "123456789012", Region: "eu-west-1", Residency: "eu", Environment: "test"}
	size := capacity.Parameters{"size": 1}
	offered := func(module string, settings capacity.Parameters, placements ...string) []capacity.Offering {
		return []capacity.Offering{{Kind: "redis", Plan: "tiny", Module: module, Placements: placements, Description: "x", Settings: settings}}
	}
	both := map[string][]string{"redis": {"kubernetes", "aws"}}
	for name, tt := range map[string]struct {
		placements []capacity.Placement
		offerings  []capacity.Offering
		older      int
		other      map[string][]string // the providers of a second module
		contract   int
		want       []string
	}{
		"whole":                   {offerings: offered("a", size, "local"), older: 1},
		"a setting that is wrong": {placements: []capacity.Placement{b}, offerings: offered("a", nil, "local"), older: 1, want: []string{"offering redis.tiny: size is missing, for 1 placements"}},
		"two faults": {offerings: offered("c", size, "local"), older: 1, contract: 1, want: []string{
			"the module a was written for version 5 of the contract of modules, and this is 4", `offering redis.tiny: there is no module "c"`}},
		"the domain's faults with the others": {offerings: offered("c", size, "nowhere"), older: 1, want: []string{
			`offering redis.tiny: there is no placement "nowhere"`, `offering redis.tiny: there is no module "c"`}},
		"module and provider do not fit": {placements: []capacity.Placement{cloud}, offerings: offered("b", size, "cloud"), older: 1, other: map[string][]string{"redis": {"gcp"}}, want: []string{
			"offering redis.tiny: redis could be made in cloud and not be used, for nothing offers an attachment there",
			"offering redis.tiny: the module b cannot make the kind redis in cloud, a placement of the provider aws"}},
		"a member that is no module": {placements: []capacity.Placement{{Name: "b", Provider: "kubernetes", Environment: "test", Modules: map[string]jsontext.Value{"cluster": nil, "a": nil}}},
			want: []string{`placement "b": "cluster" is neither a member of a placement nor a module`}},
		"one directory for two modules": {older: 1, other: both, want: []string{
			"the files of redis by the module b in local are in format2/redis, and those of redis by a in local are in format2/redis"}},
	} {
		var all []string
		for _, k := range capacity.Kinds() {
			all = append(all, k.Name)
		}
		_, err := runplane.NewRegistry(capacity.Kinds(), tt.placements, tt.offerings,
			fake{name: "a", contract: runplane.Contract + tt.contract, older: tt.older, kinds: all, providers: both},
			fake{name: "b", contract: runplane.Contract, older: tt.older, providers: tt.other})
		if got := message(err); got != strings.Join(tt.want, "\n") {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, strings.Join(tt.want, "\n"))
		}
	}
}

func message(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
