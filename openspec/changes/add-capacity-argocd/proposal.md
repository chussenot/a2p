# Proposal

## Why

The third mechanism, Argo CD, installs software from this repository. An agent that needs a
small piece of it, such as a cache, still needs a person. This change makes one requestable,
and completes the set: one kind per provisioning mechanism.

## What Changes

- A third kind, `cache`: a Redis instance of its own namespace, one Argo CD Application per
  Capacity, in `platform/a2p-caches/`, which an Application `a2p-caches` applies.
- A small chart, `platform/cache/`, which every one of these Applications installs.
- The server's identity in Kubernetes already may `get` Applications: nothing is added.

## Capabilities

### New Capabilities

- `capacity-cache`: the kind `cache`, provisioned by Argo CD.

### Modified Capabilities

None.

## Scope

In: the kind end to end on kind, including failure and release.

Out: persistence, replicas, passwords, access from outside the cluster, other software, a
version chosen by the agent. Nor access control: any pod of the cluster can reach a cache,
which the kind's description tells the agent.

## Dependencies

`add-capacity-crossplane` is merged: it brings the delivery through the checkout.

## Impact

- Code: one adapter, one entry in the registry of kinds.
- Platform: `scripts/platform.sh`, `platform/cache/`, `platform/a2p-caches/`, `platform/apps/a2p-caches.yaml`.
- Documentation: the kind in the API reference.
