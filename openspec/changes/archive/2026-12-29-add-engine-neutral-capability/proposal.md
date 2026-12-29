# Proposal

## Why

Every answer of the API names the engine: `provisioner`, the source of a condition, Kubernetes objects. That is the opposite of "agents request Capacity", and it cannot describe a bucket. Its closed forms of a connection would need a new version for each new kind. One version that names no engine ends both.

## What Changes

- Version `2027-01-01` of the capability beside the two that exist: without `provisioner`, `source` and `resources`; with described plans, `connects_by`, and one form of `connection` for all kinds.
- A kind that is added later belongs to this version; no further one is needed for a kind.
- An agent cannot name, in a reference, a Capacity whose kind its version does not have (`a2p-xrn`).
- `2026-12-24` and `2026-12-25` stay, byte for byte in their files and member for member in their answers.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `capacity-api`: what the new version says.
- `capacity-lifecycle`: the source of a condition is told in the former versions only.
- `ucp-discovery`: a third entry in the profile.
- `capacity-attachment`: a service whose kind the negotiated version lacks.

## Scope

In: schemas, negotiation, answers, samples, the reference.

Out:

- New kinds, the kind `access` (`add-object-storage-on-aws`): the value `access` of `connects_by` is in the schema and used by no kind yet.
- The catalog and Backstage: a reader is a person's tool, and there the engine is of use.
- The end of a former version.
- Another protocol. UCP `2026-08-25` stays.

## Dependencies

`add-offerings-and-placements`, for the description of plans.

## Impact

- `docs/ucp/2027-01-01/`: new. `internal/ucp`, the handlers of `internal/server`.
- Agents move by declaring the version in their profile. Nothing forces them.
