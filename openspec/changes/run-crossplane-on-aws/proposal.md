# Proposal

## Why

Terraform looks at a bucket when a pipeline runs. A bucket whose protection was opened by hand should be closed without a person, and an agent should not wait for a runner to get storage. Crossplane does both. And only a second engine for the same offering
shows that the contract is one: that an agent, a policy and a reader of the API cannot tell which engine made what they have.

## What Changes

- The module `crossplane-aws`, for `object-storage` and `access`: one Argo CD Application per Capacity, of a chart that holds managed resources.
- For each placement: a namespace, a `ProviderConfig` with its own role, an `AppProject`.
- The scenario `aws` runs once per engine, with the same requests, and compares.
- The offering `standard` is bound to Crossplane from then on, as [the matrix](../../../docs/explanation/run-plane/clouds.md#terraform-or-crossplane) recommends. Storage that Terraform made stays Terraform's.

## Capabilities

### New Capabilities

- `crossplane-execution`: how a Capacity of managed resources is delivered, observed, corrected and removed, and with which identity.

### Modified Capabilities

- `run-plane`: two engines for one offering are equal to an agent.

## Scope

In: AWS, the two kinds, one placement, the comparison.

Out:

- Compositions and composite resources ([ADR-0021](../../../docs/explanation/decisions/0021-crossplane-by-chart.md)).
- Moving a Capacity from one engine to the other.
- The kind `gitlab-group`, which stays as it is.
- Several clusters.

## Dependencies

`add-object-storage-on-aws`: the kinds, the account, the scenario.

## Impact

- `internal/runplane/crossplane`, `platform/object-storage-aws/`, `platform/access-aws/`, `platform/placements/`, two provider packages and their image, more memory on the local cluster.
- a2p gets `get` on the eight kinds of managed resource in the namespaces of placements, and on these namespaces.
