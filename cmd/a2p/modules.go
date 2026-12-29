package main

import (
	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
	"github.com/chussenot/a2p/internal/runplane/crossplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
	"github.com/chussenot/a2p/internal/server"
)

// modules is the run plane: the one place that names its modules. They read with the clients of the
// server, which can be nil for a command that observes nothing. The configuration can be empty for one that
// makes nothing.
func modules(c *server.Config, project *gitlab.Project, cluster *kube.Client) (*runplane.Registry, error) {
	return runplane.NewRegistry(capacity.Kinds(), c.Placements, c.Offerings,
		argocd.New(project, cluster),
		crossplane.New(project, cluster),
		crossplane.NewAWS(project, cluster),
		crossplane.NewGCP(project, cluster),
		terraform.New(project, cluster),
		terraform.NewAWS(project, cluster),
		terraform.NewGCP(project, cluster),
	)
}
