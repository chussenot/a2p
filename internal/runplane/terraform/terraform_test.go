package terraform

import (
	"reflect"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

func TestFile(t *testing.T) {
	kind := runplanetest.Of(New(nil, nil), "namespace")
	if path := kind.Path("team-a"); path != "terraform/platform/capacity/team-a.json" {
		t.Errorf("the file of a2p-ns-team-a is %s", path)
	}
	p := capacity.Parameters{"cpu_millicores": 500, "memory_mib": 512, "pods": 5}
	content, err := kind.Render("team-a", "alice", p)
	if err != nil {
		t.Fatal(err)
	}
	if owner, got, err := kind.Parse("team-a", content); err != nil || owner != "alice" || !reflect.DeepEqual(got, p) {
		t.Errorf("%q, %v, %v", owner, got, err)
	}
	if _, p, err := kind.Parse("team-a", []byte(`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 500}}`)); err != nil || p["pods"] != 500 {
		t.Errorf("the owner of main cannot go beyond the range: %v", err)
	}
	for _, content := range []string{
		``, `[]`, `{}`, `{"owner": "alice"}`, `{"owner": "Alice B", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`,
		`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": "5"}}`,
		`{"owner": "alice", "more": 1, "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}`,
		`{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}} {}`,
	} {
		if _, _, err := kind.Parse("team-a", []byte(content)); err == nil {
			t.Errorf("accepted %s", content)
		}
	}
}

func TestQuantity(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		same bool
	}{
		{"2000m", "2", true}, {"1024Mi", "1Gi", true}, {"1", "1000m", true}, {"1k", "1000", true}, {"1e3", "1k", true},
		{"0.5Gi", "512Mi", true}, {"1M", "1Mi", false}, {"2", "3", false}, {"", "", false}, {"x", "x", false}, {"1.2.3", "1.2.3", false},
		{"1e999", "1", false}, {"-1", "-1", false}, {"1000000000n", "1", true}, {"1E", "1e18", true},
	} {
		if got := sameQuantity(tt.a, tt.b); got != tt.same {
			t.Errorf("%s and %s: %v", tt.a, tt.b, got)
		}
	}
}

func TestConformance(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return New(g, o) },
		map[string]capacity.Settings{"namespace": {Offering: capacity.Parameters{"root_module": 1}}})
}
