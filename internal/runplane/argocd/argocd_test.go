package argocd

import (
	"encoding/json"
	"encoding/json/jsontext"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

// kind is one of the kinds of the module, with its files.
func kind(name string) runplanetest.Kind { return runplanetest.Of(New(nil, nil), name) }

func raw(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

var attached = capacity.Parameters{"service": "redis.orders", "namespace": "team-a", "alias": "cache", "rotation": 1}

// decidedFor has the settings of an offering of each kind, in a placement.
var decidedFor = func() map[string]capacity.Settings {
	all := map[string]capacity.Settings{"attachment": {Placement: elsewhere, Service: "cap-fedcba9876543210fedcba9876543210"}}
	for _, kind := range []string{"redis", "postgresql", "mysql", "rabbitmq", "kafka"} {
		settings := capacity.Parameters{"memory_mib": 96, "storage_mib": 256, "max_connections": 20}
		if kind != "postgresql" && kind != "mysql" {
			delete(settings, "max_connections")
		}
		all[kind] = capacity.Settings{Offering: settings, Placement: elsewhere}
	}
	return all
}()

var elsewhere = jsontext.Value(`{"project":"a2p-elsewhere","repository":"https://gitlab.example/platform/charts.git","revision":"v1.2.0"}`)

func TestConformance(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return New(g, o) }, decidedFor)
}
