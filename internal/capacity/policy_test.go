package capacity

import (
	"strings"
	"testing"
)

func TestParsePolicy(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}, "cache": {}}}`))
	if err != nil || p.MaxOpenChanges != DefaultOpenChanges || p.Kinds["namespace"].Max["cpu_millicores"] != 1000 {
		t.Errorf("policy = %+v, %v", p, err)
	}
	for content, want := range map[string]string{
		`{"kinds": {"namespace": {"max": {"cpu_milicores": 1000}}}}`:  "cpu_milicores",
		`{"kinds": {"namespace": {"Max": {"cpu_millicores": 1000}}}}`: "Max",
		`{"kinds": {"namespace": {"max": {"cpu_millicores": 1}}}}`:    "below its minimum",
		`{"kinds": {"gitlab-group": {"max": {"description": 5}}}}`:    "description",
		`{"kinds": {"namespaces": {}}}`:                               "namespaces",
		`{"kinds": {"cache": {}}, "max_open_change": 3}`:              "max_open_change",
		`{"kinds": {"cache": {}}, "max_open_changes": 0}`:             "max_open_changes",
		`{"max_open_changes": 3}`:                                     "kinds is missing",
	} {
		if _, err := ParsePolicy([]byte(content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", content, err, want)
		}
	}
}
