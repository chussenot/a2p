# Proposal

## Why

Agents can request a redis and attach it. They need mysql in the same way: discovered, requested with a plan, attached to a namespace, used
from a pod, rotated and released. The model, the version of the capability and the kind `attachment` exist; this change adds a kind, a
chart and the commands of an attachment for it.

## What Changes

- The kind `mysql`: one MySQL with a volume and one database, `app`, in a namespace of its own, with the plans `small` and `medium`.
- An attachment can name a `mysql`: its user, its rights and the keys of its Secret.
- Nothing that exists changes: no field, no code, no version. The name of an attachment to a `mysql` has at most 32 characters.

## Capabilities

### New Capabilities

- `capacity-mysql`: parameters, plans, resources, what an attachment gets, what proves it `ready`, what a release destroys.

### Modified Capabilities

None.

## Scope

In: mysql and attachments to it, end to end, with the proof on the cluster.

Out: a second database, a replica, the server's certificate as something to verify; a change of plan; backups and high availability, which no plan promises; network isolation.

## Dependencies

`add-redis-service`: the version `2026-12-25`, plans, attachments and `in_use`.

## Impact

- Code: `internal/capacity`, `internal/server`: one kind and its observation.
- `platform/`: the chart `mysql`, its parent Application `a2p-mysql`, the commands for `mysql` in the chart `attachment`, the admission policy.
- `docs/ucp/2026-12-25/`: unchanged. A kind is data of `GET /kinds`, not of the schema.
- `scripts/e2e.py`: the scenario `mysql`. No existing check is removed.
- One image more on the node: MySQL 9.7.
