---
title: "ADR-0007: The server only writes merge requests"
description: Why a2p serve creates a branch and a merge request and nothing else, how GitLab and Kubernetes enforce it, who owns a Capacity, and how a repeated request stays one request.
audience: contributors
---

# ADR-0007: The server only writes merge requests

Status: Accepted. Superseded in part: the memory and the owner of a request by
[ADR-0012](0012-request-and-audit-data.md), the lock by [ADR-0013](0013-consistency-and-observation.md). The
two writes and what limits them stay. Accepted requests remain in GitLab, which Argo CD reads
([ADR-0009](0009-gitlab-gitops-source.md)): `scripts/gitlab.sh pull` is gone.

## Context

An agent that can obtain resources through a server has, in effect, the server's rights. The
repository already has a reviewed path to each mechanism, with its own safeguards: protected
branches, a runner for each trust level, Argo CD's ownership of what it applies. A second
path would need all of them again.

## Decision

- **Two writes.** For each accepted request, one commit on a new branch and one merge request
  to `main` of the cluster's GitLab. The owner decides; nobody else can.
- **The platform enforces it, not only the code.** The server has a GitLab account of its
  own, Developer on one project, with a fine-grained token. Tested on GitLab 19.7.0: with it,
  merging, approving, updating a merge request, deleting a branch and committing to `main` are
  answered with 403, and another project with 404. In Kubernetes it may `get`, and no Secret.
- **One file per Capacity**, with a name derived from it, so that two requests never touch
  the same lines. What agents request is applied apart from what is written by hand.
- **GitLab is the memory.** The commit and the merge request carry a record of the request: the
  Capacity, the action, the parameters, the agent and a digest of its `Idempotency-Key`. A
  repeated request finds its merge request by the digest and gets the same receipt.
- **The branch name is the lock.** It is numbered per Capacity, and GitLab creates it with its
  commit or refuses. Of two requests at the same time, one wins, whatever server they reached.
  Tried on GitLab 19.7: 15 rounds of 3 requests, one branch each time. A merge request is not a
  lock: when two servers open that of one branch at the same instant, GitLab can make two. They
  have the same commit, to merge one merges both, and the server counts them as one.
- **The owner of a Capacity is the agent** that requested it, written in its file. Agents have
  tokens of a2p. The commit's author is the agent, its committer the server, and GitLab
  records who merged.

## Alternatives not kept

- **Writing to Kubernetes directly**, for instance a Crossplane claim. Faster, but not
  reviewed, and a second writer beside Argo CD.
- **Merging small requests automatically.** It would make the server an approver. If it is
  wanted, it belongs to GitLab's rules and to the owner, not here.
- **Passing the agent's own GitLab token through.** A better author, but each agent could
  then push any branch and skip the policy.
- **A classic `api` token.** Developer rights stop a merge, but such a token can also
  approve, comment, close and delete branches.

## Consequences

- A person is in the loop of every request, change and release. This is the point, and the
  limit: the server says "submitted", never "provisioned", in its first answer.
- A closed merge request leaves its branch: the server may not delete it. The owner can.
- The token can also commit to another branch that is not protected, since GitLab has no finer
  permission. Nothing is applied from such a branch, but a thief of the token could change its
  `.gitlab-ci.yml` and open a merge request: that runs a job on the plan runner, which reads the
  cluster except Secrets, and the Terraform state, and writes nothing.
  [ADR-0005](0005-terraform-gitlab-ci.md) accepted this for every branch. Keeping the pipeline's
  file in a project the token cannot reach would close it, at the price of a second repository.

  **Note of 2026-12-29**: this is done ([ADR-0020](0020-terraform-per-capacity.md)). The pipeline comes from `root/a2p-pipelines`, which the token can
  neither read nor change, and the jobs that a2p's account starts run no code of the branch. What remains is a commit of the thief on another person's
  branch, once that person starts a job there. The token got one more permission, to read what a job published. The account is a Reporter of
  the second project too, without which GitLab starts no pipeline for it.
- Accepted requests are commits GitHub lacks. The owner brings them back through a pull request
  with `scripts/gitlab.sh pull`; until then `scripts/gitlab.sh push` refuses.
- Whoever may edit a merge request's description can change its record. That is the owner.
- The records are readable by whoever reads the project. They hold no secret.
