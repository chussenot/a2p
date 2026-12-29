package main

import (
	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
	"github.com/chussenot/a2p/internal/runplane/crossplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
	"github.com/chussenot/a2p/internal/server"
)

// modules is the run plane: the one place that names its modules. They read GitLab with the client of the
// server, which can be nil for a command that observes nothing. The configuration can be empty for one that
// makes nothing.
func modules(c *server.Config, project *gitlab.Project) (*runplane.Registry, error) {
	return runplane.NewRegistry(capacity.Kinds(), c.Placements, c.Offerings,
		argocd.New(project),
		crossplane.New(project),
		crossplane.NewAWS(project),
		crossplane.NewGCP(project),
		terraform.New(project),
		terraform.NewAWS(project),
		terraform.NewGCP(project),
	)
}
