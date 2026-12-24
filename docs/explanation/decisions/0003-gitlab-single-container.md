---
title: "ADR-0003: GitLab runs in the cluster as one container"
description: GitLab is installed in the kind cluster by Argo CD from GitLab's all-in-one image, set for low memory, instead of from GitLab's Helm chart.
audience: contributors
---

# ADR-0003: GitLab runs in the cluster as one container

Status: Accepted

## Context

The owner asked for GitLab in the kind cluster, installed by Argo CD. The cluster is
one node on a machine with 4 cores and 16 GB of memory without swap, shared with the
agents' builds ([the machine](../../reference/harness.md#session-machine)), and a pod
has no outbound network ([ADR-0002](0002-local-platform.md)).

## Decision

- **GitLab's all-in-one image, as one Deployment.** `gitlab/gitlab-ce` holds every
  service (PostgreSQL, Redis, Gitaly, Puma, Sidekiq, nginx). It is one image to load
  into the node and one pod to watch.
- **Set for low memory**, after the settings GitLab documents for a memory-constrained
  machine: one Puma process, a small Sidekiq, no monitoring stack, no agent server.
- **Community Edition.** It is under the MIT licence. The Enterprise Edition without
  a licence key gives the same features under other terms, which is a legal choice
  for the owner.
- **No password in the repository.** GitLab generates the password of `root` at its
  first start; the repository is public.
- **Plain manifests in `platform/gitlab/`**, applied by the Argo CD Application
  `platform/apps/gitlab.yaml`. GitLab's settings are in the Deployment, so a commit
  changes them.
- **Data on one volume of the cluster**, removed with the Application: this GitLab is
  for trying things, not for keeping them.

## Alternatives not kept

- **GitLab's Helm chart.** It is what GitLab supports on Kubernetes, and what a real
  installation would use. It starts about fifteen pods from as many images and asks
  for more memory than this machine can give next to the builds; GitLab does not
  recommend it for a small machine either. To move to it, replace `platform/gitlab/`
  with the chart
  ([what a chart needs](../../how-to/run-platform.md#add-an-application)).
- **GitLab outside the cluster**, as a Docker container on the host. Argo CD would
  not install it, and nothing in the cluster could reach it by a Service name.
- **Waiting for GitLab at session start.** A first start takes minutes, so
  `A2P_KIND=platform` starts the applications and does not wait for them.

## Consequences

- This is not how GitLab is run in production: nothing learnt here about its
  installation carries over to the chart. Its API, its CI configuration and its
  behaviour do.
- No runner is installed: a pipeline is created and stays pending.
  [ADR-0005](0005-terraform-gitlab-ci.md) has since added one, for Terraform.
- No container registry, no Pages, no agent server for Kubernetes.
- A new cloud session starts an empty GitLab: the cluster does not outlive the machine.
- GitLab adds its memory and disk to every session that starts the platform
  ([the figures](../../reference/harness.md#session-machine)).
