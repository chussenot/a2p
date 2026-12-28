---
title: "ADR-0005: Terraform is a third way to provide resources, applied by GitLab CI"
description: Resources can also be written in Terraform, planned on a merge request and applied by a pipeline of the cluster's GitLab once merged, with one runner that may only read and one that may write.
audience: contributors
---

# ADR-0005: Terraform is a third way to provide resources, applied by GitLab CI

Status: Accepted. Changed for the Capacities that agents request by [ADR-0020](0020-terraform-per-capacity.md).

## Context

The platform's resources come from manifests that Argo CD applies
([ADR-0002](0002-local-platform.md)) and from Crossplane objects, such as the GitLab
groups ([ADR-0004](0004-crossplane-packages.md)). The owner asked for a third way,
Terraform, applied by GitLab CI on merge from a template kept in this repository.

GitLab had no runner ([ADR-0003](0003-gitlab-single-container.md)), and a job runs in a
pod, which has no outbound network. A branch can change `.gitlab-ci.yml`, so the rules
written there cannot be what stops a branch from applying.

## Decision

- **Terraform beside the other two, not in their place.** Each resource has one owner:
  [which way for what](../providing-resources.md).
- **Plan on the merge request, apply on the default branch.** The two jobs are in
  `templates/terraform.yml`, which takes the directory as an input; `.gitlab-ci.yml`
  includes it for `terraform/platform/`.
- **Two runners, two identities.** `terraform-plan` takes jobs from any branch, and its
  service account reads the cluster, except Secrets, and the state. `terraform-apply`
  takes jobs from protected branches only, and its service account writes the kinds of
  resource `terraform/` uses. GitLab and Kubernetes enforce this, not the pipeline's file.
  One GitLab Runner process serves both; Crossplane creates the two runners in GitLab and
  writes their tokens to Secrets, so no token is in git.
- **The state in the cluster**, in a Secret, with Terraform's `kubernetes` backend. It is
  created and removed with the cluster it describes.
- **An image with the providers in it**, built by `scripts/platform.sh up` and loaded into
  the node, since a job can download nothing.

Tested: from a branch that was not merged and had a modified `.gitlab-ci.yml`, a job for
the apply runner stayed pending, and `terraform apply` on the plan runner was refused by
Kubernetes.

## Alternatives not kept

- **State managed by GitLab.** GitLab and the cluster can be rebuilt separately. If only
  GitLab is, the state is lost while the resources remain; if only the cluster is, the
  state describes resources that are gone.
- **One runner for both jobs.** Any branch could then apply, by editing `.gitlab-ci.yml`.
- **OpenTofu.** Terraform is under HashiCorp's Business Source Licence, which allows this
  use. OpenTofu is the alternative if the licence comes to matter.

## Consequences

- Terraform corrects a change made by hand only when a pipeline runs. Argo CD and
  Crossplane do so continuously.
- The apply computes its own plan. If the cluster changed after the review, what is
  applied is not exactly what was read in the merge request.
- In a new cluster the plan fails until an apply has run once: `terraform init` creates
  the empty state, which the plan's identity may not do. `scripts/gitlab.sh push` pushes
  `main`, which applies.
- Any branch can read the state through the plan runner: no secret value belongs in it.
- A new kind of resource needs a rule in `platform/gitlab-runner/access.yaml` first.
  Namespaces, quotas and limit ranges can be written in the whole cluster, not only in
  the namespaces Terraform made.
- No pipeline destroys anything when the platform is removed: `scripts/platform.sh down`
  deletes the namespaces labelled `app.kubernetes.io/managed-by=terraform`.
- GitHub stays where this repository's pull requests are merged. A merge there reaches
  GitLab, and is applied, only at the next `scripts/gitlab.sh push`. The GitLab project
  merges by fast-forward, so that a merge there adds no commit GitHub lacks.
- Applies run one at a time. That an older pipeline cannot be applied after a newer one
  relies on GitLab's default for deployments and was not tested.
- The runner's configuration names the x86_64 helper image: an arm64 machine needs another.
