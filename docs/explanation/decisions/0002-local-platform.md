---
title: "ADR-0002: The local platform is installed from the repository by Argo CD"
description: Argo CD and Crossplane run in the kind cluster from files kept in platform/, and Argo CD reads the local checkout instead of GitHub.
audience: contributors
---

# ADR-0002: The local platform is installed from the repository by Argo CD

Status: Accepted. The point "Argo CD reads the local checkout" is superseded by
[ADR-0009](0009-gitlab-gitops-source.md).

## Context

The owner asked for Argo CD and Crossplane in the kind cluster of a session, with
every file in the repository. On a Claude Code cloud machine a pod has no outbound
network: it cannot pull an image, clone from GitHub, or fetch a Helm chart.

## Decision

- **The upstream files are copied into `platform/`.** Argo CD's release manifest and
  Crossplane's Helm chart are kept as released; what this project changes is in
  separate patch and `Application` files. An install needs no network beyond the
  images, and a bump shows as a diff.
- **Argo CD is applied with `kubectl`, and installs everything else.**
  `platform/root.yaml` makes it install each `Application` of `platform/apps/`;
  Crossplane is the first. Argo CD renders the chart, so no Helm is installed.
- **Argo CD reads the local checkout.** `scripts/platform.sh` serves the main checkout
  read-only to the cluster's network with `git daemon`, under a Service name, so the
  manifests name no address. What Argo CD installs is what is committed
  on the checked-out branch; nothing has to be pushed first.
- **Argo CD is changed as little as possible.** Its images are used from the node
  instead of pulled, and it asks the checkout for changes every 30 seconds. Argo CD 3
  already tracks resources by annotation and knows the health of Crossplane's kinds,
  which older versions had to be told.

Considered and not kept: Argo CD reading GitHub through the session's proxy (the
proxy listens on the machine's own loopback address, which a pod cannot reach),
mounting the checkout into the node (the cluster would depend on one machine's paths,
and by default git refuses a repository owned by another user than the one reading
it), and fetching the upstream files at install time (the repository would not hold
what runs).

## Consequences

- A commit on the main checkout's branch changes what Argo CD installs within a
  minute; a commit in a worktree changes nothing until its branch is merged. Argo CD's
  own files are applied only by `scripts/platform.sh up`.
- The repository carries about 2 MB of upstream YAML, replaced at each bump.
- Crossplane providers and functions cannot be installed in a cloud session. They
  need a registry the cluster can reach, which is a later decision. Two settings
  Crossplane recommends for Argo CD concern providers and wait for that decision:
  hiding `ProviderConfigUsage` and a higher Kubernetes client rate.
- On a machine where Argo CD can reach GitHub, the same files work with another
  `repoURL`; `scripts/platform_test.sh`, which requires the local one, must then change.
