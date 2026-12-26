# Proposal

## Why

Agents can request a redis and attach it. They need kafka in the same way: discovered, requested with a plan, attached to a namespace, used
from a pod, rotated and released. The model, the version of the capability and the kind `attachment` exist; this change adds a kind, a
chart and the commands of an attachment for it.

## What Changes

- The kind `kafka`: one Kafka broker with a volume, in a namespace of its own, with the plans `small` and `medium`.
- An attachment can name a `kafka`: its user, its rights and the keys of its Secret.
- Nothing that exists changes: no field, no code, no version.

## Capabilities

### New Capabilities

- `capacity-kafka`: parameters, plans, resources, what an attachment gets, what proves it `ready`, what a release destroys.

### Modified Capabilities

None.

## Scope

In: kafka and attachments to it, end to end, with the proof on the cluster.

Out: more brokers, a schema registry, Connect, TLS; a change of plan; backups and high availability, which no plan promises; network isolation.

## Dependencies

`add-redis-service`: the version `2026-12-25`, plans, attachments and `in_use`.

## Impact

- Code: `internal/capacity`, `internal/server`: one kind and its observation.
- `platform/`: the chart `kafka`, its parent Application `a2p-kafka`, the commands for `kafka` in the chart `attachment`, the admission policy.
- `docs/ucp/2026-12-25/`: unchanged. A kind is data of `GET /kinds`, not of the schema.
- `scripts/e2e.py`: the scenario `kafka`. No existing check is removed.
- One image more on the node: Apache Kafka 4.4.
