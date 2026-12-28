# Proposal

## Why

There is one way to get a `redis`: with the plans of the code, from Argo CD, in the one cluster. An operator who wants another size, another cluster or an account in a cloud has to change a2p. And once there are several places, someone has to say who may use which: a new
line of configuration must not hand a production account to every agent.

## What Changes

- The configuration declares *placements*, where something can be made, and *offerings*, which bind a plan of a kind to a module, to settings and to placements. Without them a2p is as it was.
- A policy lists the placements an agent may use, and names each plan that the configuration added. What is not listed is refused.
- The control plane chooses the placement at the acceptance, by a rule that can be read, records it, and never changes it.
- Files of a configured offering are at `capacity/<module>/<placement>/<kind>/<name>.json`, with their settings in them. Existing files stay where they are.
- For Argo CD, a placement names the project, and the repository and revision of the charts, which were constants of the code. The cluster refuses a requested Application that has any other.
- A second placement on the local cluster shows it: offered to one agent and refused to another.

## Capabilities

### New Capabilities

- `capacity-offerings`: offerings, placements, the choice, what an agent sees of it.

### Modified Capabilities

- `agent-access`: a policy opens placements and configured plans.
- `capacity-lifecycle`: the path of a file depends on the module and the placement too.
- `run-plane`: a kind can have several modules, and the registry checks offerings.
- `capacity-attachment`: the path of its file. `gitops-source`: requested Applications can read what their placement states.
- `capacity-redis`, `capacity-postgresql`, `capacity-mysql`, `capacity-rabbitmq`, `capacity-kafka`: what they say of plans and paths is about the plans of the code.

## Scope

In: the model, the configuration, the policy, the format 2 of the module `argocd`, one more placement on the local cluster.

Out:

- Any cloud, and any role: `add-object-storage-on-aws`.
- Region and residency in the agent's API: with `add-engine-neutral-capability`.
- A placement in another cluster: a2p reads one (`prepare-production`).
- Moving a Capacity to another placement, scores, prices, a fallback when a placement is down ([ADR-0019](../../../docs/explanation/decisions/0019-offerings-and-placements.md)).
- Offerings in the database, or changed without a restart.

## Dependencies

`separate-run-plane`, `record-executions`.

## Impact

- `internal/capacity` (policy, offerings), `internal/runplane` (order, registry), `internal/runplane/argocd` (format 2), `internal/store` (migration `0010`), `internal/server`, `cmd/a2p`.
- `platform/`: one parent Application and one `AppProject` for the new directory.
- The configuration file gets two optional members, a policy one.
