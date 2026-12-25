# Proposal

## Why

Argo CD reads the main checkout of one machine, through a `git daemon` that `scripts/platform.sh`
starts. Two defects follow:

- An accepted request reaches Crossplane and Argo CD only after the owner runs `scripts/gitlab.sh
  pull` in that checkout. The merge is the decision, and something else is still needed.
- When the machine restarts, the daemon is gone and all nine Applications fail with
  `ComparisonError: connection refused` (seen on 2026-12-25). GitOps stops, and nothing says so
  but Argo CD's own status.

GitLab already holds what was decided, and runs in the same cluster.

## What Changes

- Argo CD reads `http://gitlab.gitlab.svc/root/a2p.git`, branch `main`, for every Application.
- `scripts/platform.sh up` installs GitLab from the checkout with `kubectl apply` when it is
  missing, sends the repository, registers a read-only deploy token, and only then hands over to
  Argo CD, which owns GitLab from then on.
- `scripts/gitlab.sh push` merges GitHub's `main` into GitLab's instead of refusing when GitLab has
  accepted requests. `scripts/gitlab.sh argocd` makes and rotates the deploy token.
  `scripts/gitlab.sh backup` keeps a copy of GitLab's `main`, and `platform.sh down` makes one.
- `scripts/platform.sh repair-gitlab`, for a commit that broke GitLab. Argo CD can no longer remove GitLab's volume.
- **Removed**: the `git daemon`, the Service and EndpointSlice `checkout`, the served link, and
  `scripts/gitlab.sh pull`.

## Capabilities

### New Capabilities

- `gitops-source`: what Argo CD reads, with which right, how it starts from nothing, how a merge
  reaches the cluster and how that is observed.

### Removed Capabilities

- `checkout-delivery`: its rules on observing the delivery move to `gitops-source`.

### Modified Capabilities

- `capacity-requests`: accepted requests no longer return to GitHub.
- `capacity-cache`: one scenario named the checkout.

## Scope

In: the source, the bootstrap, the credential, the way from GitHub to GitLab, the teardown.

Out: a webhook from GitLab to Argo CD; TLS inside the cluster; mirroring accepted requests to
GitHub; GitLab as a high-availability service; moving `a2p serve` into the cluster.

## Dependencies

None. It can ship before or after the other changes of the control plane.

## Impact

- Platform: `platform/root.yaml`, `platform/apps/*.yaml`, `scripts/platform.sh`, `scripts/gitlab.sh`.
- Code: `CacheSource` in `internal/capacity/kind.go`, one message in `internal/server/delivery.go`.
- Tests: `scripts/platform_test.sh`, `scripts/gitlab_test.sh`, `scripts/e2e.py`.
- A contributor's habit: a commit in the main checkout no longer changes the cluster. It is tried
  with `GITLAB_MAIN=HEAD scripts/gitlab.sh push`.
- Decision: [ADR-0009](../../../docs/explanation/decisions/0009-gitlab-gitops-source.md).
