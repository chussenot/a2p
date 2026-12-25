# Proposal

## Why

The registry and the events now hold the whole story of each Capacity, and only SQL can read it. An agent cannot see why
its Capacity degraded last night. An administrator cannot answer "who created this, with what, who merged it, when was it ready, who released
it" without knowing the tables. And the Capacities of a revoked agent can be released by nobody.

## What Changes

- `GET /capacities/{id}/history` for the owner.
- `a2p capacity list | show | release` and `a2p audit` for administrators.
- The explanation of what each layer knows: desired state, accepted change, provisioning, observed state, availability.

## Capabilities

### New Capabilities

- `capacity-history`: who can read which history, in which form, and what an administrator may do to a Capacity.

### Modified Capabilities

- `agent-access`, `capacity-requests`: an administrator can release a Capacity, as the author of the commit.
- `capacity-api`: one operation more.

## Scope

In: reading the history, the release by an administrator, the proof of the whole control plane.

Out: a web console; giving a Capacity to another agent (it changes the file and deserves its own rules); exports to other systems, which can
read `a2p audit --json`; a version bump of the capability, since nothing that exists changes.

## Dependencies

`add-capacity-observer`.

## Impact

- Code: `internal/server`, `internal/store`, `cmd/a2p`.
- `docs/ucp/2026-12-24/`: one path and its definitions more; every existing definition stays byte for byte.
