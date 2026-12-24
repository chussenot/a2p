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

`platform/a2p-groups/`, with one file per group, no waves, and the
Application `a2p-groups`. Without waves Argo CD applies every object and does not wait for
their health. The namespace and the server's right to read it are in `platform/a2p/`: beside
the requests, they would go with them, and the server could no longer say that a group is gone. The
Application prunes and heals by itself, has `allowEmpty`, so that the last group can be released, has `SkipDryRunOnMissingResource`, since the provider's kinds come later in a
new cluster, and `retry` with `limit: 20`, 10 seconds to 1 minute apart, and `refresh: true`,
so that a retry takes the owner's correction.

`scripts/platform.sh up` does not wait for it. `down` deletes it before `gitlab-provider`, which
has to be there to let the groups go.

### The evidence of the execution

`A` is the accepted revision of `add-capacity-server` and `C` the compared revision of the
parent Application. `contains(X, A)` is
`merge_base(X, A) == A`, asked of GitLab. First match wins:

| Facts | Execution |
|---|---|
| Application absent or unreadable | cannot be known |
| condition `ComparisonError`: Argo CD then reports no revision at all | failed |
| `C` is not a commit (Argo CD can say `HEAD`), or is unknown to GitLab | cannot be known |
| `C` does not contain `A` | waiting |
| the Capacity's own entry in `status.resources` is `Synced`, or, for a removal, there is none | succeeded |
| the last operation is on a revision that contains `A`, and the Capacity's own entry in its result is `SyncFailed` | failed |
| that operation `Succeeded`: the object was changed since | succeeded |
| that operation `Failed` or `Error` | failed |
| anything else | running |

The Capacity's own entry comes first because `operationState` belongs to the whole
Application: the next operation, for another agent's Capacity, replaces it. Argo CD writes
`status.resources` and `C` from the same comparison. While it retries, Argo CD reports the
operation as `Running`; the entry already says `SyncFailed`.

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

- [An object that the API server refuses holds up every request of its kind, since Argo CD
  first tries all objects without applying them] → the server renders one tested shape from
  bounded values; if it happens, the owner removes the file.
- [A forgotten `pull` looks like a stuck request] → the reason `awaiting_execution` and its
  message name the missing step.
- [`operationState` belongs to the whole Application] → a failure counts only when the
  resources do not match.
- [The rows depend on two status fields of Argo CD] → the end-to-end test meets each phase
  with the pinned version.
