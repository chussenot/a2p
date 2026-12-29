package capacity

import (
	"strings"
	"testing"
)

func TestParsePolicy(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}, "cache": {"max_capacities": 3}}}`))
	if err != nil || p.Kinds["namespace"].MaxCapacities != nil || *p.Kinds["cache"].MaxCapacities != 3 || p.MaxOpenChanges != DefaultOpenChanges || p.Kinds["namespace"].Max["cpu_millicores"] != 1000 {
		t.Errorf("policy = %+v, %v", p, err)
	}
	for content, want := range map[string]string{
		`{"kinds": {"namespace": {"max": {"cpu_milicores": 1000}}}}`:  "cpu_milicores",
		`{"kinds": {"namespace": {"Max": {"cpu_millicores": 1000}}}}`: "Max",
		`{"kinds": {"namespace": {"max": {"cpu_millicores": 1}}}}`:    "below its minimum",
		`{"kinds": {"gitlab-group": {"max": {"description": 5}}}}`:    "description",
		`{"kinds": {"cache": {"max_capacities": 0}}}`:                 "cache: max_capacities",
		`{"kinds": {"cache": {"max_capacities": "3"}}}`:               "max_capacities",
		`{"kinds": {"cache": {"max_capacity": 3}}}`:                   "max_capacity",
		`{"kinds": {"namespaces": {}}}`:                               "namespaces",
		`{"kinds": {"cache": {}}, "max_open_change": 3}`:              "max_open_change",
		`{"kinds": {"cache": {}}, "max_open_changes": 0}`:             "max_open_changes",
		`{"max_open_changes": 3}`:                                     "kinds is missing",
		`{"kinds": {"cache": {}}, "placements": []}`:                  "placements is an empty list",
		`{"kinds": {"cache": {}}, "placements": ["local", "local"]}`:  "local",
		`{"kinds": {"cache": {}}, "placements": ["../x"]}`:            "../x",
	} {
		if _, err := ParsePolicy([]byte(content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", content, err, want)
		}
	}
}

// A policy lists the values an agent may use. One that cannot be set is refused: an empty
// list, a value that the kind does not list, a list for a parameter without listed values.
func TestPolicyValues(t *testing.T) {
	addLater(t)
	p, err := ParsePolicy([]byte(`{"kinds": {"later": {"values": {"plan": ["tiny"]}, "max": {"size": 5}}, "namespace": {}}}`))
	if err != nil || len(p.Kinds["later"].Values["plan"]) != 1 || p.Kinds["later"].Values["plan"][0] != "tiny" || p.Kinds["namespace"].Values != nil {
		t.Errorf("policy = %+v, %v", p, err)
	}
	for content, want := range map[string]string{
		`{"kinds": {"later": {"values": {"plan": []}}}}`:                       "plan",
		`{"kinds": {"later": {"values": {"plan": null}}}}`:                     "plan",
		`{"kinds": {"later": {"values": {"plan": ["tiny", "Huge!"]}}}}`:        "Huge!",
		`{"kinds": {"later": {"values": {"size": ["1"]}}}}`:                    "size",
		`{"kinds": {"later": {"values": {"plans": ["tiny"]}}}}`:                "plans",
		`{"kinds": {"later": {"Values": {"plan": ["tiny"]}}}}`:                 "Values",
		`{"kinds": {"later": {"values": {"plan": "tiny"}}}}`:                   "plan",
		`{"kinds": {"later": {"max": {"plan": 5}}}}`:                           "plan",
		`{"kinds": {"namespace": {"values": {"cpu_millicores": ["1000"]}}}}`:   "cpu_millicores",
		`{"kinds": {"gitlab-group": {"values": {"description": ["a team"]}}}}`: "description",
	} {
		if _, err := ParsePolicy([]byte(content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", content, err, want)
		}
	}
}
