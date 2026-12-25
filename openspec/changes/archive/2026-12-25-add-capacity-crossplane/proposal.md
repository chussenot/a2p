# Proposal

## Why

After `add-capacity-server`, an agent can obtain a namespace, provisioned by Terraform. The
GitLab groups of the platform are provisioned by Crossplane and still need a person. This
change makes one of them requestable, and with it settles how the server follows a request
through the step that Terraform does not have: the main checkout, which Argo CD reads.

## What Changes

- A second kind, `gitlab-group`: a private group at the top level of the cluster's GitLab.
- The server observes the delivery of `main` to Argo CD, and Crossplane's object.
- `platform/a2p-groups/`, applied by an Application of its own, `a2p-groups`, so that a
  request that fails holds up neither the groups written by hand nor the platform's start.
- The server's identity in Kubernetes may also `get` the Applications in `argocd` and the
  groups in the namespace `a2p-groups`.

## Capabilities

### New Capabilities

- `checkout-delivery`: how the state on `main` reaches the kinds that Argo CD applies, and
  how that is observed.
- `capacity-gitlab-group`: the kind `gitlab-group`, provisioned by Crossplane.

### Modified Capabilities

None. The lifecycle, the API, the requests and the access rules apply as they are.

## Scope

In: the kind end to end on kind, including failure and release.

Out: subgroups, projects, members, any visibility but private; moving the checkout forward,
which stays the owner's act; making Argo CD read GitLab.

## Dependencies

`add-capacity-server` is merged.

## Impact

- Code: one adapter in `internal/server`, one entry in the registry of kinds.
- Platform: `scripts/platform.sh` (`up` and `down`), `platform/a2p/access.yaml`, `platform/apps/a2p-groups.yaml`, `platform/a2p-groups/`.
  `platform/gitlab-groups/` does not change.
- Documentation: the kind in the API reference, the owner's step in the how-to.
