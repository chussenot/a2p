# Design

## Context

See proposal.md. The shared design is in `add-capacity-server`, the delivery through the
checkout in `add-capacity-crossplane`. Observed on the platform:

- The Application `platform` applies every file of `platform/apps/` and prunes what
  disappears. An Application with the finalizer removes its resources before it goes.
- `scripts/platform.sh` waits for the Applications in `platform/apps/*.yaml`: a `.json` file
  is applied by Argo CD and not waited for, which suits a Capacity.
- The node runs `redis:8.10.1-alpine` for Argo CD. `scripts/platform.sh images` finds an
  `image:` in any YAML of `platform/` that is not a template, so the chart's values are enough
  to have it loaded in a new node.
- `status.sync.comparedTo.source` is the source that the reported status is about.
- kind's network plugin, kindnet, enforces NetworkPolicy; the end-to-end test proves it.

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
  file["platform/apps/a2p-cache-x.json"] --> root[Application platform]
  root -- execution --> app[Application a2p-cache-x]
  app -- reconciliation --> ns[Namespace, Redis, Service, policy]
  chart[platform/cache] --> app
```

### The values are the parameters

The file has `spec.source.helm.valuesObject` with `memoryMiB` and `name`. The chart computes
the container's limit: the memory of the cache, half as much again and 32 MiB, since Redis
needs more than it stores.

### Phase of a cache

| Facts | Object | Works |
|---|---|---|
| Application absent | `absent` | |
| Its source, values or owner differ, or it is being deleted | `different` | |
| As desired, `comparedTo` is another source | `matching` | not yet |
| As desired, `Synced` and `Healthy` | `matching` | yes |
| As desired, an error condition, a failed operation, or `Degraded` | `matching` | error |
| As desired, anything else | `matching` | not yet |

The namespace is listed as a resource too: `matching` when `Active`, and what a release
waits for.

### Access to the cache

Without a password, since a password would have to be in git or in a Secret the server may not
read. The policy admits namespaces by a label, which only somebody who may edit a namespace
can set: today the owner.

### Testing

As before, plus `scripts/e2e.sh argocd`: a request, the wait before the delivery, `ready`, a
key written and read from an admitted pod and refused from another, a change of memory seen in
Redis, a Deployment changed by hand and put back, a pod made to fail, release.

## Risks / Trade-offs

- [Any Application could be written in `platform/apps/`] → the server renders this one shape
  only, the parameters are one bounded number, and the owner reads the merge request.
- [A cache uses memory of the node] → 256 MiB at most each, and the owner accepts each one.
- [Argo CD bumps its Redis image, and the chart keeps the old one] → both are loaded in the
  node; `scripts/platform_test.sh` compares them so that they move together.
