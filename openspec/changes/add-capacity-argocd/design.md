# Design

## Context

See proposal.md. The shared design is in `add-capacity-server`, the delivery through the
checkout in `add-capacity-crossplane`. Observed on the platform:

- An Application with the finalizer removes its resources before it goes.
- Argo CD does not judge the health of an Application that another one applies, so a broken
  cache leaves `a2p-caches` healthy.
- An Application whose directory becomes empty is not pruned automatically unless its policy
  has `allowEmpty`.
- The node runs `redis:8.10.1-alpine` for Argo CD. `scripts/platform.sh images` finds an
  `image:` in any YAML of `platform/` that is not a template, so the chart's values are enough
  to have it loaded in a new node.
- `scripts/platform.sh up` waits for each file of `platform/apps/*.yaml`, which must not include
  `a2p-caches`.
- `status.sync.comparedTo.source` is the source that the reported status is about.
- A NetworkPolicy has no effect on this machine: kind's network plugin needs a kernel with
  `CONFIG_NFT_QUEUE`, and this one has none. Tested: a refused pod still got its answer.

## Goals / Non-Goals

**Goals:** a cache an agent can really use, through the same functions.

**Non-Goals:** a catalogue of software. A second one would be another kind, with its own chart
and limits, decided when somebody asks.

## Decisions

### One Application per cache

An alternative was one Application for all of them, with an ApplicationSet or a directory of
Deployments. One each gives every Capacity its own status, health and removal, which is the
evidence the lifecycle needs, and one file, which the requests need.

```mermaid
flowchart LR
  file["platform/a2p-caches/x.json"] --> root[Application a2p-caches]
  root -- execution --> app[Application a2p-cache-x]
  app -- reconciliation --> ns[Namespace, Redis, Service]
  chart[platform/cache] --> app
```

`a2p-caches` has a directory of its own rather than `platform/apps/`, and the same policy as
`a2p-groups`, for the reasons given in `add-capacity-crossplane`. The
directory has a README, since git keeps no empty one and Argo CD reads only YAML and JSON there.

### The values are the parameters

The file has `spec.source.helm.valuesObject` with `memoryMiB`, `name` and `owner`, which the
chart writes as the annotation of the namespace. The chart computes
the container's limit: the memory of the cache, half as much again and 32 MiB, since Redis
needs more than it stores.

### Phase of a cache

| Facts | Object | Works |
|---|---|---|
| Application absent | `absent` | |
| Its source, values or owner differ, or it is being deleted | `different` | |
| As desired, `comparedTo` is another source | `matching` | not yet |
| As desired, `Synced` and `Healthy` | `matching` | yes |
| As desired, an error condition, a refused object, a failed operation, or `Degraded` | `matching` | error |
| As desired, anything else | `matching` | not yet |

While the file is on `main`, the Application's row alone decides the phase: a namespace that is
not there yet is part of the reconciliation. The namespace is listed too, `matching` when
`Active`, but counts only for a release and for whether the name is free.

A refused object is read from the result of the operation, since Argo CD goes on trying for some
minutes before it calls the operation itself failed.

### The chart states its one replica

Argo CD puts back only what the chart says. Without `replicas`, a cache that somebody scaled to
zero would stay `Synced` and `Healthy`, and be reported as `ready`.

### A pod that does not start

Argo CD calls a Deployment `Degraded` only once Kubernetes gave up a rollout. The chart sets
`progressDeadlineSeconds` to 60, rather than 10 minutes by default. Kubernetes stops watching the
deadline once a rollout succeeded: a pod that fails later leaves the cache `reconciling`.

### A change replaces the pod

The Deployment has the strategy `Recreate`. With a rolling update, the end-to-end run found a
cache reported as `ready` whose first client waited two minutes: its connection had gone to the
address of the old pod. The content is lost at a change either way.

### Access to the cache

None. A password would have to be in git, or in a Secret that the server may not read and the
agent could not get. A NetworkPolicy would look like protection and give none here. So the
kind says that a cache is open to the cluster, and the owner accepts each request knowing it.
A later change can add credentials once there is a way to hand a secret to an agent.

### Testing

As before, plus `scripts/e2e.sh argocd`: a request, the wait before the delivery, `ready`, a
key written and read from another namespace, a change of memory seen in
Redis, a Deployment changed by hand and put back, release; and a second cache whose namespace the
test makes before the merge, with a quota that admits no pod, to see `degraded`.

## Risks / Trade-offs

- [Any Application could be written in `platform/a2p-caches/`] → the server renders this one shape
  only, the parameters are one bounded number, and the owner reads the merge request.
- [A cache uses memory of the node] → 256 MiB at most each, and the owner accepts each one.
- [Argo CD bumps its Redis image, and the chart keeps the old one] → both are loaded in the
  node; `scripts/platform_test.sh` compares them so that they move together.
