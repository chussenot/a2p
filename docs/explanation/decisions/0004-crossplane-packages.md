---
title: "ADR-0004: Crossplane packages come from a registry on this machine"
description: Crossplane installs its GitLab provider from a registry container next to the kind cluster, reached over HTTP at a fixed private address.
audience: contributors
---

# ADR-0004: Crossplane packages come from a registry on this machine

Status: Accepted

## Context

The GitLab groups are to be managed from git, which needs Crossplane's provider for
GitLab. Crossplane downloads a package itself, from inside a pod, and a pod has no
outbound network. [ADR-0002](0002-local-platform.md) concluded that no provider could
be installed until a registry the cluster can reach was chosen; this record chooses it.

Two limits were found by testing. Crossplane refuses plain HTTP to a registry addressed
by a cluster DNS name, and accepts it for a private IP address. The node's containerd
wants HTTPS, so the node cannot pull the provider's image from such a registry.

## Decision

- **A registry container on the machine**, on Docker's `kind` network.
  `scripts/platform.sh up` starts it and pushes into it every Crossplane package the
  manifests name.
- **A fixed private address in the cluster**, given by a Service. An `ImageConfig`
  rewrites `xpkg.crossplane.io/` to it, so the manifests keep the packages' public names.
- **The provider's image is loaded into the node** under its rewritten name, like every
  other image: the registry serves Crossplane, not the node.

## Alternatives not kept

- **TLS on the registry**, with its authority given to Crossplane and to containerd. The
  node could then pull too, but there are more parts to create and keep in step.
- **Giving pods the session's proxy.** It ties the cluster to one session.
- **A registry inside the cluster.** Pushing to it needs a port-forward.

## Consequences

- A new or bumped package needs `scripts/platform.sh up` after the commit, as a new
  image does. Only packages named in the manifests are served: one that another package
  depends on must be named too.
- The address is written in `platform/gitlab-provider/imageconfig.yaml`, and
  `scripts/platform_test.sh` checks that it is an address of the cluster's services.
- The provider's token cannot be in git. `scripts/platform.sh up` writes it into a
  Secret once GitLab answers, so `up` does one thing a commit cannot.
- GitLab keeps a removed group for days before deleting it. Without
  `removeFinalizerOnPendingDeletion: true`, the `Group` object, and
  `scripts/platform.sh down`, would wait for that; every group sets it. For the same
  reason a subgroup has a later sync wave than its parent, and is removed first.
- The two settings Crossplane recommends for Argo CD, which ADR-0002 left for this
  decision, are still not set.
