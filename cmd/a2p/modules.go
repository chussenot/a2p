package main

import (
	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/argocd"
	"github.com/chussenot/a2p/internal/runplane/crossplane"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// modules is the run plane: the one place that names its modules. They read with the clients of the
// server, which can be nil for a command that observes nothing.
func modules(project *gitlab.Project, cluster *kube.Client) (*runplane.Registry, error) {
	return runplane.NewRegistry(capacity.Kinds(),
		argocd.New(project, cluster),
		crossplane.New(project, cluster),
		terraform.New(project, cluster),
	)
}
