# Design

## Context

See proposal.md. The shared design is in `add-capacity-server`. Observed on the platform:

- Argo CD reads the checkout every 30 seconds, with pruning and self-healing. A directory
  source reads `.json` like `.yaml`.
- `platform/gitlab-groups/` uses sync waves. With them a synchronisation waits for the health of
  each wave, and no other starts meanwhile: one refused group would hold up all the others.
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

### A directory and an Application for what agents request

`platform/a2p-groups/`, with its namespace and one file per group, no waves, and the
Application `a2p-groups`. Without waves Argo CD applies every object and does not wait for
their health. `scripts/platform.sh up` waits until this Application is synchronised, not until
it is healthy. The namespace keeps the directory from being empty.

### The evidence of the execution

`A` is the last commit of `main` that touched the file, `C` the compared revision and `L`
the last synchronised one of the parent Application. `contains(X, A)` is
`merge_base(X, A) == A`, asked of GitLab. First match wins:

| Facts | Execution |
|---|---|
| Application absent or unreadable | cannot be known |
| condition `ComparisonError`: Argo CD then reports no revision at all | failed |
| `C` empty or unknown to GitLab | cannot be known |
| `C` does not contain `A` | waiting |
| `L` contains `A` and its operation succeeded | succeeded |
| the last operation `Failed` or `Error` on a revision that contains `A` | failed |
| an operation running, or the Application `OutOfSync` | running |
| the Application is `Synced` | succeeded |

`Synced` alone is enough in the last row: when the checkout already had the object as
desired, Argo CD has nothing to synchronise and `L` stays behind.

The message is that of the Capacity's own entry in `operationState.syncResult.resources`. The
Application's other messages can name another agent's Capacity: they go to the log only.

```mermaid
sequenceDiagram
  participant O as Owner
  participant G as GitLab
  participant C as Main checkout
  participant A as Argo CD
  participant X as Crossplane
  O->>G: merge
  Note over G,C: provisioning, awaiting_execution
  O->>C: scripts/gitlab.sh pull
  A->>C: reads HEAD, 30 s at most
  A->>X: applies the Group (provisioning, executing)
  X->>G: creates the group (reconciling)
  Note over X,G: Synced and Ready: ready
```

### JSON files beside the YAML

One object per file, written by `encoding/json`. A YAML library would be a dependency for the
same bytes, and Argo CD reads both.

### Moving the checkout

`scripts/gitlab.sh pull`, from `add-capacity-server`, merges GitLab's `main` into the
checked-out branch and sends the branch to GitLab. The second half matters here: GitLab then
has the very commit that Argo CD reads, and can say whether it contains the accepted one.

The end-to-end test uses a clone of its own: it points the address that `git daemon` serves
at the clone for the time of the run and puts it back at the end. The files and the branch of
the working checkout are not touched. Argo CD is: it follows the clone meanwhile, which is
why the run refuses to start when a Capacity exists.

### Testing

As before, plus `scripts/e2e.sh crossplane`: a request, the wait before the delivery, `ready`,
the group seen by the administrator in GitLab, a change of description, a provider error made
by creating a group at the path beforehand, during which another request becomes `ready`,
release, and the same name again.

## Risks / Trade-offs

- [A forgotten `pull` looks like a stuck request] → the reason `awaiting_execution` and its
  message name the missing step.
- [`operationState` belongs to the whole Application] → a failure counts only when the
  resources do not match.
- [The rows depend on two status fields of Argo CD] → the end-to-end test meets each phase
  with the pinned version.
