package argocd

import (
	"encoding/json"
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

func TestConformance(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module { return New(g, o) })
}
