package crossplane

import (
	"testing"

	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

func TestConformance(t *testing.T) {
	runplanetest.Run(t, func(g *runplanetest.GitLab) runplane.Module { return New(g) }, nil)
}
