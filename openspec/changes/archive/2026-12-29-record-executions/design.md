# Design

## Identities

| Identity | Made by | Example | Lives in |
|---|---|---|---|
| Capacity | a2p, at the acceptance | its `uid` | `capacity` |
| Operation | a2p, at the acceptance | `req-01J…`, also in branch, commit and merge request | `request` |
| Accepted revision | GitLab, at the merge | a commit of `main` | `request.merged_sha` |
| Execution | The engine | pipeline `1234`; the revision that Argo CD's operation synchronised | `request.run_*` |

An execution covers a request when its revision *contains* the request's commit. So the engine need not know requests, one execution can cover several, and one request can be covered by several, one after the other.

## What a module says

```go
type Description struct { /* … */ Format int }   // the newest it has; it reads and writes 1..Format
type Order struct { /* … */ Format int }          // 1 in this change; an offering of the configuration means 2

type Run struct {
    ID       string    // unique inside its engine
    URL      string    // empty when it has no page
    Revision string    // the commit it worked on
    Began, Ended time.Time // zero while unknown
}
```

| Module | `ID` | `Revision` | Times |
|---|---|---|---|
| `terraform` | The pipeline's | The pipeline's commit | Of the apply job |
| `argocd`, `crossplane` | The revision and the start of the operation of the parent Application | `syncResult.revision` | `startedAt`, `finishedAt` of the operation |

An Argo CD operation has no id of its own; revision and start are unique for an Application. When Argo CD finds nothing to do for a commit there is no operation: the run then has the compared revision and no times.

## The database

Migration `0009_execution_records.sql` only adds, because the former server works on it during a rollout (`database`, "Previous program on a new schema"):

```sql
ALTER TABLE capacity ADD module text, ADD format integer CHECK (format > 0); -- both, or none
ALTER TABLE request ADD run_id text, ADD run_url text, ADD run_revision text, ADD run_began_at timestamptz, ADD run_ended_at timestamptz;
GRANT INSERT (module, format) ON capacity TO a2p_server;
GRANT UPDATE (run_id, run_url, run_revision, run_began_at, run_ended_at) ON request TO a2p_server;
```

- A Capacity without a module is one of the time when each kind had one: it has the module that made its kind then, in format 1. The former server inserts such rows during a rollout, and the import does for a merge request without a file on `main`, whose record names no module. So neither column can be NOT NULL, and nothing needs to be filled in: the rule is one expression in SQL, in every query that reads a Capacity. It lists the kinds of that time and never changes. It does not ask the registry, so that a program without a module can still name what it lacks.
- `pipeline_id` and `pipeline_url` stay, and are written for pipelines as today, when the request is concluded: the API of agents shows them, and the former server writes them. The `run_*` are written as soon as the execution is seen, so the address has a column of its own.

Module and format of a Capacity change only when a merged request rewrote its file in another format. This change makes no such request, so the server gets no right to do it.

## Rules

- The execution of a request is written by the observation that sees it, in its transaction, *while the request is merged or failed*, as today for the pipeline. Once it has succeeded or was superseded, its execution stays, but for an end that was not known yet, as everything can match before the job ends: every later commit on `main` is executed too and contains the request's, and would otherwise replace the execution of every Capacity.
- Among executions whose revision contains the request's commit, the module says which counts: the newest that succeeded, else the newest. When several merges are executed between two observations, it can be one after that which applied the commit: the engine cannot always tell which one changed an object. Argo CD synchronises a whole Application, so its last operation can be about others: when that one failed or has not ended and the object is synchronised, the last of the Application's history that contains the commit did it.
- No new event. `request.failed` and `request.succeeded` have the pipeline in their data today; they get the run of every engine. So a failure and the retry that succeeded name both executions. Agents do not read this part of the data, as today.
- At the start, every living Capacity must have its module, and that module must read its format. Checked once, by one query of distinct pairs; a server that lacks one exits. A rollout that removes a module must therefore end its Capacities first.
- When an agent changes or releases a Capacity that this server cannot read, or asks for its name, the answer is 503 with a time to try again. The same holds for an attachment that refers to it.
- A server that runs already meets what a newer one accepted. So the two queries that hand out work, deliveries and observations, ask only for modules and formats that this server's registry has. Without that, an old server would look for a file at the path it knows, find none, and end the Capacity as released.

## What is asked of an execution, and where it is

| Asked | Answer |
|---|---|
| Idempotency | Of the request: its key. Of the execution: engines converge on `main` |
| Cancellation | By the owner in the engine: `execution_canceled`. a2p cancels nothing |
| Timeout | The engine's: a job's timeout, the limit of Argo CD's retries. Then `failed`. A provider that never ends is `reconciling`, and `run_began_at` says since when |
| Progress | `awaiting_execution`, `executing`, then resources one by one |
| Partial failure | `partially_applied`, with a state per resource |
| Retry | The owner's, in the engine. A new run replaces the former one |

## Security

The address and id of a run are GitLab's and hold no secret. They are for administrators: what agents get does not change, because the versions are closed. The history shows an execution for pipelines only, as today. A run's message can name another agent's Capacity; it is not stored, as today.

## Migration and compatibility

Both versions of the server can run on the new schema, side by side and one after the other. The way back is the former program; what it does not know stays in its columns. The history of `a2p capacity show` keeps its lines and gets new ones.

## Tests

The migration on a database with a Capacity of each kind; the statements of the former server on the new schema, with its role; a retry in GitLab; an Application synchronised twice; ten later commits on `main`, which change no request that has succeeded; a start without a module, with a registry made for the test; the conformance test extended with formats.

## Acceptance

1. After the scenario `terraform`, a request has the pipeline of its apply, its commit and both times; after a canceled and repeated job it has the second one, and the event names both.
2. The same for `crossplane` and `argocd`, with Argo CD's operation.
3. During the rollout from the version before, on the cluster, the former server accepts and observes on the new schema.
