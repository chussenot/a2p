---
title: "ADR-0009: Argo CD reads the cluster's GitLab"
description: Why GitLab's main is the only source of Argo CD, how an empty cluster gets there although Argo CD installs GitLab, and which credential it uses.
audience: contributors
---

# ADR-0009: Argo CD reads the cluster's GitLab

Status: Accepted. Supersedes the part of [ADR-0002](0002-local-platform.md) on the local checkout.

## Context

Argo CD read the main checkout of one machine through a `git daemon`. It was the only source a pod could reach
before the cluster had a GitLab. Since [ADR-0003](0003-gitlab-single-container.md) it has one, and
[ADR-0007](0007-git-only-writes.md) made its `main` the place where requests are decided. A decision still
needed a command in the checkout to take effect, and a restart of the machine stopped GitOps.

GitLab is itself installed by Argo CD, so Argo CD cannot read from it at first.

## Decision

- **One source.** Every Application reads `main` of `root/a2p` at `http://gitlab.gitlab.svc`.
- **GitLab is applied once by hand, then adopted.** `scripts/platform.sh up` applies `platform/gitlab` with `kubectl`, as it
  does Argo CD, only while GitLab does not exist. Then it sends the repository, registers the credential
  and hands over. Argo CD finds its own manifests and owns them from then on.
- **A deploy token**, `read_repository` only, 90 days, in a Secret of `argocd`. Tried on GitLab 19.7.0: it fetches, a push
  is answered 403, the API 404. It is replaced in place, and the former one is deleted only once the new one works.
- **Polling** every 30 seconds. Measured from merge to cluster: 2 to 45 seconds.
- **One way.** GitHub's `main` is merged into GitLab's. Accepted requests stay in GitLab.

## Alternatives not kept

- **A bootstrap Application on a local source, then a second root.** It keeps the daemon alive for the first
  minutes, and a second source tends to stay.
- **GitLab outside Argo CD.** Its version would no longer follow git.
- **A webhook.** Saves less than a minute, needs a secret and a hole in GitLab's rules on local addresses, and polling
  must stay for what it misses.
- **The administrator's or the server's token.** Both can write.
- **TLS inside the cluster.** Two pods of one node and a token that only reads. With GitLab elsewhere, the address becomes `https`
  and its authority goes to `argocd-tls-certs-cm`; verification is never turned off.

## Consequences

- A merge is all it takes. Nothing on the machine has to run.
- **GitLab's volume is now the only place that holds the accepted requests.** Argo CD may not remove it, `scripts/gitlab.sh backup` copies
  its `main`, and a new GitLab is not filled with a commit that lacks what lives in the cluster, since Argo CD and Terraform would remove it.
- While GitLab is down, nothing can be changed through Git, GitLab included. `scripts/platform.sh repair-gitlab` is the way out: it
  pauses Argo CD, which would otherwise undo the repair.
- Argo CD says `Synced` for about 3 minutes after its credential stopped working. `platform.sh status` shows the age
  of the comparison.
- A commit in the checkout no longer changes the cluster; it is sent with `GITLAB_MAIN=HEAD scripts/gitlab.sh push`, and taken back with a revert.
