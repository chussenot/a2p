# Design

## Context

See proposal.md. The shared design is in `add-capacity-server`. Observed on the platform:

- The Application `gitlab-groups` reads `platform/gitlab-groups/` from the checkout every 30
  seconds, with pruning and self-healing. A directory source reads `.json` like `.yaml`.
- `status.sync.revision` moves with the checkout. `status.operationState.syncResult.revision`
  stays at the last synchronisation that had something to do.
- Crossplane sets `observedGeneration` on `Synced`, not on `Ready`. The provider fills
  default values into the spec, which raises the generation: only the fields that a2p writes
  are compared.
- GitLab schedules a removal, renames the group to `<path>-deletion_scheduled-<id>` and
  accepts a new group at the old path at once.

## Goals / Non-Goals

**Goals:** the second kind through the same functions; the delivery rules in one place, for
the Argo CD kind to use.

**Non-Goals:** following the group inside GitLab: the server's token cannot see groups, and
giving it that right would widen it for one message.

## Decisions

### The evidence of the execution

`A` is the last commit of `main` that touched the file, `C` the compared revision and `L`
the last synchronised one of the parent Application. `contains(X, A)` is
`merge_base(X, A) == A`, asked of GitLab. First match wins:

| Facts | Execution |
|---|---|
| Application absent or unreadable | cannot be known, `argocd_unavailable` |
| `C` unknown to GitLab | cannot be known, `revision_unknown` |
| `C` does not contain `A` | waiting |
| a comparison error, or an operation `Failed` or `Error` on a revision that contains `A` | failed |
| an operation running, or the Application `OutOfSync` | running |
| `L` contains `A`, or the Application is `Synced` | succeeded |

`Synced` alone is enough in the last row: when the checkout already had the object as
desired, Argo CD has nothing to synchronise and `L` stays behind.

```mermaid
sequenceDiagram
  participant O as Owner
  participant G as GitLab
  participant C as Main checkout
  participant A as Argo CD
  participant X as Crossplane
  O->>G: merge
  Note over G,C: provisioning, awaiting_execution
  O->>C: git pull from GitLab
  A->>C: reads HEAD, 30 s at most
  A->>X: applies the Group (provisioning, executing)
  X->>G: creates the group (reconciling)
  Note over X,G: Synced and Ready: ready
```

### JSON files beside the YAML

One object per file, written by `encoding/json`. A YAML library would be a dependency for the
same bytes, and Argo CD reads both.

### Moving the checkout

`scripts/gitlab.sh pull` brings GitLab's `main` into the checked-out branch by fast-forward,
or explains why it cannot. It is the owner's command and only a shortcut for two git ones.
The end-to-end test uses a clone of its own: it points the address that `git daemon` serves
at the clone for the time of the run and puts it back at the end, so the working checkout is
not touched.

### Testing

As before, plus `scripts/e2e.sh crossplane`: a request, the wait before the delivery, `ready`,
the group seen by the administrator in GitLab, a change of description, a provider error made
by taking the provider's token away and giving it back, release, and the same name again.

## Risks / Trade-offs

- [A forgotten `pull` looks like a stuck request] → the reason `awaiting_execution` and its
  message name the missing step.
- [`operationState` belongs to the whole Application] → a failure counts only when the
  resources do not match; the message is Argo CD's own.
- [The rows depend on two status fields of Argo CD] → the end-to-end test meets each phase
  with the pinned version.
