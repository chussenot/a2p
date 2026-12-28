# Proposal

## Why

Nothing that a2p provides is outside its cluster. The first resource in a cloud has to show that the separation holds: that an agent asks for storage and not for a bucket of a provider, that a2p gets no credential of a cloud, and that a
workload reaches its data as itself. Object storage is the best first one: every media workload needs it, it is ready in seconds, and it is cheap to make and to remove.

## What Changes

- The kind `object-storage`: a private, encrypted, versioned place for objects, with a stated interface. Its plans are offerings of the configuration.
- The kind `access`: the ServiceAccount of a workload may use one service, reading or writing. No key and no Secret.
- The module `terraform-aws`: the module `terraform` with root modules for AWS and backends in S3.
- What an account needs once, written as Terraform and applied by its administrator: trust in GitLab and in the cluster, a state bucket, the two roles, the boundary.
- A scenario on a real account.

## Capabilities

### New Capabilities

- `capacity-object-storage`: what the kind promises, wherever it is made, and how it ends.
- `capacity-access`: grants to workloads.
- `cloud-placement`: what an account or project gives to a2p's run plane, and what it withholds.

### Modified Capabilities

- `capacity-lifecycle`: names and ownership marks of resources in a cloud.
- `agent-access`: what a2p can do in a cloud, which is nothing.
- `catalog-access`: kinds with other connections.

## Scope

In: one offering, `standard`, in one development account and region; provision, observe, change, drift, release, access, recovery.

Out:

- Crossplane (`run-crossplane-on-aws`) and GCP (`add-object-storage-on-gcp`).
- Keys of our own (KMS), replication, a CDN, notifications, restriction to a VPC, storage classes: settings to add when someone needs one.
- Quotas on bytes or cost. S3 has none; [F](../../../docs/explanation/run-plane/migration.md#phases) adds labels for attribution.
- Emptying a bucket on release: a2p never deletes objects.
- A production account.

## Dependencies

`run-terraform-per-capacity`, `add-engine-neutral-capability`. From outside: an AWS account for tests and someone who may set it up once.

## Impact

- `internal/capacity` (two kinds), `internal/runplane/terraform` (provider AWS), `terraform/modules/aws/{object-storage,access}`, `terraform/bootstrap/aws/`, `scripts/e2e.py`.
- a2p's own rights do not change.
