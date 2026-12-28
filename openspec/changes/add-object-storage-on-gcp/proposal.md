# Proposal

## Why

Two engines on one cloud prove that engines can be replaced. A second cloud proves that providers can, and shows which differences are real. Google Cloud differs where it matters: names of buckets are global, a deleted object is kept and billed, identities are bound instead of assumed, and the usual S3 client does not work with them.

## What Changes

- The modules `terraform-gcp` and `crossplane-gcp`, for `object-storage` and `access`.
- What a project needs once: a pool for GitLab, one for the clusters, a state bucket, the identities and their limits.
- An offering `gcs-standard`, whose interface is `gcs`. It is not `standard` in another place.
- The scenario `gcp`, for both engines.

## Capabilities

### New Capabilities

None. That is what this change has to show: the kinds and the contract hold a second cloud.

### Modified Capabilities

- `capacity-object-storage`: the interface `gcs`, and what a plan must say on GCP.
- `capacity-access`: principals instead of roles.
- `cloud-placement`: how a project limits what a2p's identities can grant.

## Scope

In: one development project, one region, both kinds, both engines.

Out:

- HMAC keys and with them the S3 interface on Cloud Storage: they are long-lived secrets.
- Multi-region locations, storage classes, keys of our own.
- Signed URLs, which federated identities cannot make.
- An abstraction over the client libraries of both clouds.

## Dependencies

`add-object-storage-on-aws` for the kinds; `run-crossplane-on-aws` for the module of Crossplane, sections 1 to 4: the code, not the proof on AWS. From outside: a GCP project for tests and someone who may set it up once.

## Impact

`internal/runplane/{terraform,crossplane}`, `terraform/modules/gcp/`, `terraform/bootstrap/gcp/`, `platform/{object-storage-gcp,access-gcp,gcp-provider}/`, `scripts/e2e.py`.
