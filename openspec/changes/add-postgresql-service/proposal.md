# Proposal

## Why

Agents can request a redis and attach it. They need postgresql in the same way: discovered, requested with a plan, attached to a namespace, used
from a pod, rotated and released. The model, the version of the capability and the kind `attachment` exist; this change adds a kind, a
chart and the commands of an attachment for it.

## What Changes

- The kind `postgresql`: one PostgreSQL with a volume and one database, `app`, in a namespace of its own, with the plans `small` and `medium`.
- An attachment can name a `postgresql`: its user, its rights and the keys of its Secret.
- Nothing that exists changes for an agent: no field, no code, no version. The job of an attachment asks the kind's file of commands for
  the further keys of its Secret; a redis has none.

## Capabilities

### New Capabilities

- `capacity-postgresql`: parameters, plans, resources, what an attachment gets, what proves it `ready`, what a release destroys.

### Modified Capabilities

None.

## Scope

In: postgresql and attachments to it, end to end, with the proof on the cluster.

Out: extensions, a second database, a replica; a change of plan; backups and high availability, which no plan promises; network isolation.

## Dependencies

`add-redis-service`: the version `2026-12-25`, plans, attachments and `in_use`.

## Impact

- Code: `internal/capacity`, `internal/server`: one kind and its observation.
- `platform/`: the chart `postgresql`, its parent Application `a2p-postgresql`, the commands for `postgresql` in the chart `attachment`, the admission policy.
- `docs/ucp/2026-12-25/`: unchanged. A kind is data of `GET /kinds`, not of the schema.
- `scripts/e2e.py`: the scenario `postgresql`. No existing check is removed.
- No image more on the node: PostgreSQL 18 is there for a2p's own database. The chart has its own pin of it, the same version today, so that a bump of a2p's database does not move the data of the agents.
