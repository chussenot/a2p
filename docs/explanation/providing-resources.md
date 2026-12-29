---
title: Three ways to provide capacity
description: What capacity means here, when a resource belongs to Argo CD, to Crossplane or to Terraform, and why it has only one of them as its owner.
audience: contributors
---

# Three ways to provide capacity

**Capacity** is any resource the platform can create for whoever needs it: a namespace
with a quota, a GitLab group, a cache. It does not mean cluster nodes. The same
three tools create all of it, and each resource has one of them. A kind is not bound to a
tool: an [offering](../reference/cli.md#offerings) names it. A Capacity is: its tool is recorded with it and never changes. Today there is only one to choose for each kind:

| | Argo CD | Crossplane | Terraform |
|---|---|---|---|
| Choose it for | What runs in the cluster: the platform itself, and what agents request there | Something with an API outside Kubernetes that must be kept in its state continuously | Something whose change should be planned and reviewed before it happens, or that only has a Terraform provider |
| Example | GitLab, its runner, a cache | The GitLab groups | A namespace with a quota |
| Written in | Manifests in `platform/`, and in `capacity/argocd/` what agents request from an offering | Crossplane objects in `platform/`, which Argo CD applies | `terraform/platform/`, and in `capacity/terraform/` what agents request from an offering |
| Applied by | Argo CD, once the change is on GitLab's `main` | The same | A GitLab pipeline, once the change is on `main` |
| Shows the effect first | No | No | Yes, the plan in the merge request |
| Corrects a change made by hand | Continuously | Continuously | Only when a pipeline applies: after a merge, or when a person starts one. The daily one looks at what has a state of its own, and leaves it |
| How to | [Change what runs](../how-to/run-platform.md#change-what-runs) | [Add or remove a GitLab group](../how-to/manage-gitlab-groups.md) | [Provide resources with Terraform](../how-to/provide-resources-with-terraform.md) |

## One owner per resource

Never describe the same resource in two of them. Each puts back the state it was given, so
two owners that disagree undo each other: Argo CD within moments, Terraform at the next
apply. To move a resource, remove it from one before adding it to the other.

The files of agents follow the same rule. Each directory of them is read by one tool, and one made from an offering names it:
`capacity/<module>/<placement>/`.

Why Terraform was added, and why it is applied this way, is in
[ADR-0005](decisions/0005-terraform-gitlab-ci.md). Why each Capacity from an offering has a state of its own, and why its
file brings data and no code, is in [ADR-0020](decisions/0020-terraform-per-capacity.md).
