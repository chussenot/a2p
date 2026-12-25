# Proposal

## Why

An agent can get a namespace and a `cache` that anyone in the cluster can read. It cannot get a data service that is its own: nothing makes a
credential, nothing brings it to the agent's pods, and nothing takes it back. This change gives the first such service, redis, complete:
discovered, requested with a plan, attached to a namespace, used from a pod, rotated and released. The four services that follow add a chart
and a script each, and nothing to the model.

## What Changes

- Version `2026-12-25` of the capability, served beside `2026-12-24`: listed values and immutability of a parameter, whether a kind is attachable,
  a `connection` reference in a Capacity, the outcome `in_use`. A client of `2026-12-24` sees no later kind and no new field.
- The kind `redis`: one Redis with a volume and users, in a namespace of its own, with the plans `small` and `medium`.
- The kind `attachment`: a credential for one service in one `namespace` Capacity of the same agent, under an alias; a rotation by a
  change request; a revocation by its release.
- A service or a namespace that an attachment names cannot be released.
- The cluster refuses an object of an attachment in a namespace of another agent.
- `cache` does not change.

## Capabilities

### New Capabilities

- `capacity-redis`: parameters, plans, resources, what proves it `ready`, what a release destroys.
- `capacity-attachment`: references, how the credential is made, delivered, rotated and revoked, what proves it `ready`, what is in use.

### Modified Capabilities

- `ucp-discovery`: two versions of the capability, and which one is negotiated.
- `capacity-requests`: a replay under another version; which refusals rest on the registry.
- `capacity-lifecycle`: what the live evidence of an attachment is; an attachment that was repaired is `degraded` though its provider reports no error.
- `capacity-history`: an administrator cannot release what an attachment names.
- `capacity-api`: kinds belong to a version; `values`, `immutable` and `attachable` of a kind; `connection`; `in_use`; a refusal that the negotiated version cannot name is 403 `forbidden`, which the first sentence of "Business outcomes" now leaves room for.
- `agent-access`: a policy lists the values an agent may ask for; no credential of a service reaches the server.

## Scope

In: redis and attachments to it, end to end, with the proof on the cluster.

Out: the four other services, each its own change; Backstage; a change of plan; TLS; backups and high availability, which no plan
promises; network isolation, which this cluster cannot give; quotas on the number of services.

## Dependencies

None. Decisions: [ADR-0014](../../../docs/explanation/decisions/0014-services-and-attachments.md),
[ADR-0016](../../../docs/explanation/decisions/0016-capability-versions.md).

## Impact

- Code: `internal/capacity`, `internal/ucp`, `internal/server`, `internal/store`.
- `docs/ucp/2026-12-25/`: new. `docs/ucp/2026-12-24/`: byte for byte as it is.
- `platform/`: charts `redis` and `attachment`, their two parent Applications, the image of the jobs, two new admission policies, and the cache's extended to `a2p-redis-*`.
- `scripts/e2e.py`: the scenario `redis`. No check of the existing scenarios is removed.
- The server's rights in GitLab, in Kubernetes and in PostgreSQL do not grow, and `TestOnlyWrites` does not change.
