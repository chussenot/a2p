# Design

## Context

See proposal.md for why. The data model, the write path and the ACP boundary are decided in
[ADR-0006](../../../docs/explanation/decisions/0006-capacity-model.md),
[ADR-0007](../../../docs/explanation/decisions/0007-git-only-writes.md) and
[ADR-0008](../../../docs/explanation/decisions/0008-acp-boundary.md). What follows was
traced in the code and observed on the running platform on 2026-12-24, not taken from the
documentation:

| | Terraform | Crossplane | Argo CD |
|---|---|---|---|
| Desired state | `terraform/platform/` | `platform/gitlab-groups/` | `platform/apps/` |
| Read from | GitLab's `main` | the main checkout's `HEAD`, by `git daemon` | the same |
| Started by | a pipeline of `main`, when `terraform/platform/**` changed | Argo CD's Application `gitlab-groups`, every 30 s | the Application `platform`, every 30 s |
| Executed by | the job `apply terraform/platform`, on the runner `terraform-apply` | Argo CD applies the object, then `provider-gitlab` reconciles it | Argo CD applies the child Application, then reconciles it |
| Success | the job's status | `Synced` and `Ready` on the object | `Synced` and `Healthy` on the Application |
| Drift | corrected by the next apply only | corrected continuously | corrected continuously (`selfHeal`) |
| Deletion | the apply destroys it | Argo CD prunes the object, the provider deletes the group | Argo CD prunes the Application, whose finalizer removes the rest |
| Identity | service account `terraform-apply` | the token of `crossplane-system/gitlab-token` | Argo CD's controller |

Between a merge in GitLab and Argo CD lies a step no system does: the owner brings the main
checkout to GitLab's `main`. Only the later two changes meet it.

Observed on GitLab 19.7.0 CE, with a service account of role Developer and a fine-grained
token, in a project made for the test and removed:

- Creating a commit with `branch` and `start_branch` creates the branch, or fails with 400
  when it exists: an atomic claim on a name.
- A second merge request for the same branch is refused with 409.
- Merge, approve, update and branch deletion answer 403 `insufficient_granular_scope`;
  a commit to `main` answers 403; another project answers 404.
- Merge requests are found by a word of their description immediately after creation.
- With fast-forward merges, a merge request behind `main` cannot be merged until the owner
  rebases it, which changes its commit's id. `merge_commit_sha` stays null.
- `repository/merge_base` answers 400 for a commit GitLab does not have.

## Goals / Non-Goals

**Goals:** one place that decides the phase, with no input or output; one small adapter per
kind; no Go dependency; every retry safe without a store.

**Non-Goals:** a plug-in system for providers; more than one GitLab project; more than one
replica, although two would be safe; caching of status; metrics and traces (logs only, until
there is something to read them).

## Decisions

### Components

```mermaid
flowchart LR
  agent[Agent] -- HTTPS, UCP --> serve[a2p serve]
  serve -- fetches --> profile[Agent's UCP profile]
  serve -- "branch + merge request" --> gitlab[GitLab root/a2p]
  serve -. "get" .-> kube[Kubernetes API]
  owner[Owner] -- merges --> gitlab
  gitlab -- pipeline of main --> tf[Terraform apply]
  tf --> kube
  owner -- brings main to --> checkout[Main checkout]
  checkout --> argo[Argo CD] --> kube
  argo --> xp[Crossplane] --> ext[GitLab groups]
```

| Package | Has | Knows nothing of |
|---|---|---|
| `internal/capacity` | ids, kinds, parameters, the record of a request, the phase | HTTP, GitLab, Kubernetes |
| `internal/gitlab` | the few API calls, one of them a write of a commit, one of a merge request | Capacity |
| `internal/kube` | `get` of one object by path | Capacity |
| `internal/ucp` | the profile, `UCP-Agent`, resolution, negotiation, envelopes | Capacity's rules |
| `internal/server` | configuration, routes, authentication, orchestration, logs | |

`internal/gitlab` exposes no general "request" function, so a third kind of write needs a new
exported method, which `TestOnlyWrites` counts. Kubernetes and GitLab are called with
`net/http`: a client library would bring dozens of modules for four calls.

### The phase is a pure function

The server gathers facts, then calls one function without input or output. First match wins:

| # | On `main` | Facts | Phase, reason |
|---|---|---|---|
| 1 | no | no change of the server names it | outcome `not_found` |
| 2 | no | the latest change is a `create` and open | `requested`, `awaiting_merge` |
| 3 | no | the latest change is a `create` and closed | `rejected`, `closed_without_merge` |
| 4 | no | a resource could not be read | `unknown`, `<source>_unavailable` |
| 5 | no | no resource exists | `released`, `resources_gone` |
| 6 | no | a resource exists, execution failed or canceled | `failed`, `release_failed` |
| 7 | no | a resource exists, execution waiting | `releasing`, `awaiting_execution` |
| 8 | no | a resource exists | `releasing`, `executing` |
| 9 | yes | a resource could not be read | `unknown`, `<source>_unavailable` |
| 10 | yes | all match and work | `ready`, `observed` |
| 11 | yes | all match, the provider reports an error | `degraded`, `provider_error` |
| 12 | yes | all match | `reconciling`, `awaiting_provider` |
| 13 | yes | execution waiting | `provisioning`, `awaiting_execution` |
| 14 | yes | execution running | `provisioning`, `executing` |
| 15 | yes | execution failed or canceled, some match | `failed`, `partially_applied` |
| 16 | yes | execution failed or canceled | `failed`, `execution_failed` or `execution_canceled` |
| 17 | yes | execution succeeded | `drifted`, `differs_from_main` |
| 18 | yes | execution cannot be known | `unknown`, `execution_unknown` |

Rows 4 to 8 are reached only when something of the Capacity was merged and its file is gone,
through a release or by the owner's hand. The merge requests are read before the file: a
merge between the two reads is then seen as an open change of a file on `main`, never as a
release.

`Accepted` is `True` for "On `main`: yes" (`on_main`), otherwise `False`
(`not_on_main`). `Applied` is `True` when the execution succeeded (`executed`), `False` when
it waits, runs, failed or was canceled (its reason), `Unknown` otherwise. `Available` is
`True` in `ready`, `Unknown` when a resource could not be read, otherwise `False`, with the
reason of the phase.

```mermaid
stateDiagram-v2
  [*] --> requested: merge request
  requested --> rejected: closed
  requested --> provisioning: merged
  provisioning --> reconciling: object accepted
  provisioning --> ready: resources match and work
  provisioning --> failed: execution failed
  failed --> provisioning: run again, or a new merge
  reconciling --> ready
  reconciling --> degraded: provider error
  degraded --> ready: provider recovers
  ready --> degraded: provider error
  ready --> drifted: changed outside git
  drifted --> ready: applied again
  ready --> provisioning: change merged
  ready --> releasing: release merged
  releasing --> released: resources gone
  releasing --> failed: execution failed
  released --> requested: requested again
```

`unknown` can replace any phase after the merge while a source does not answer.

### Which commit, and has it been executed

The accepted revision is the last commit of `main` that touched the Capacity's file
(`repository/commits?path=…&ref_name=main`), whoever made it. It exists for a creation, a
change and a removal, and survives the rebase that changes the ids of a merge request's
commits. For Terraform the execution is read from the newest pipeline of `main`: if
`merge_base(pipeline, accepted)` is the accepted commit, its apply job tells; if not, the
execution waits. The newest is the right one because each apply covers all of `main`. A push
that does not touch Terraform makes no apply job, so the newest pipeline *with that job* is
meant.

### Requesting, step by step

```mermaid
sequenceDiagram
  participant A as Agent
  participant S as a2p serve
  participant G as GitLab
  participant O as Owner
  A->>S: POST /capacities, Idempotency-Key
  S->>S: authenticate, negotiate, validate, policy
  S->>G: merge requests with this request digest?
  G-->>S: none (one: replay its receipt, or 409)
  S->>G: merge requests of the Capacity, file on main
  S->>G: commit on the new branch a2p/kind/name/n
  S->>G: merge request
  S-->>A: 202, receipt
  O->>G: reads the plan, merges
  A->>S: GET /capacities/id
  S->>G: file, last commit, change, execution
  S->>S: Kubernetes: resources, then the phase
  S-->>A: phase and evidence
```

- **Checks run in this order**, and the first that fails answers: token (401), `UCP-Agent`
  (400), profile binding (403), negotiation, key (400), body and the kind's own ranges,
  replay. Then, for a creation: kind in the policy (403), the policy's limits, name. For a
  change: ownership, kind in the policy, limits, no change. For a release: ownership only.
  Last, for all: open change, then the limit on open changes. A replay thus still gets its
  receipt after the policy was reduced.
- **A name is free** when it is not on `main`, no other agent has an open creation of it, and
  none of its resources exists. The last one matters: a name released by one agent and
  requested by another before the removal was executed would hand over the namespace with
  what is in it. Once absent, nothing creates the resource again before the new merge.
- **Digests.** Request: SHA-256 of `agent`, a zero byte, and the key. Fingerprint: SHA-256
  of the canonical JSON of action, id and parameters. Both in lower-case hexadecimal.
- **The record** is one JSON object: `capacity`, `kind`, `name`, `action`, `agent`,
  `parameters` (absent for a release), `request`, `fingerprint`. It is the body of the
  commit after the trailers' fields, and a fenced block of the merge request.
- **Finding by digest**: `search=<digest>&in=description&author_username=<server>`, then an
  exact comparison of the parsed record. The same with the id for the changes of a Capacity.
  Every page is read.
- **The branch is taken**: read its commit's record, create its merge request (409 means
  that another did), then replay if it is the same request or answer `change_in_progress`.
  A branch whose commit has no valid record is somebody else's: 502 `upstream_refused`.
- **A process-wide lock** around the writes makes the limit on open changes exact within
  one server; the branch protects against another server.
- **Ambiguous** is a network error or a 5xx on either write. Nothing is retried by the
  server: the agent retries with its key, and the rule above finds what was done.

### Failure and recovery

```mermaid
flowchart TD
  W{Write to GitLab} -->|commit unknown| R1[503 outcome_unknown]
  W -->|merge request unknown| R1
  R1 --> Retry[Agent retries with the same key]
  Retry --> F{Digest in a merge request?}
  F -->|yes| Receipt[Receipt]
  F -->|no| B{Branch exists?}
  B -->|yes, same request| MR[Create its merge request] --> Receipt
  B -->|no| W
```

After the merge every recovery belongs to the owner: run the job again, fix `main`, or merge
a new request. The server reports the result, whoever caused it.

### Contracts

Paths are relative to the endpoint `<public_url>/v1`. The schemas are
`docs/ucp/2026-12-24/capacity.json`, and `rest.openapi.json` refers to them, as UCP asks.

```json
{"kind": "namespace", "name": "team-a",
 "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}
```

```json
{"ucp": {"version": "2026-08-25", "status": "success",
         "capabilities": {"io.github.chussenot.platform.capacity": [{"version": "2026-12-24"}]}},
 "receipt": {"id": "namespace.team-a", "action": "create",
             "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5},
             "change": {"number": 7, "url": "http://…/merge_requests/7", "submitted_at": "…"},
             "message": "Submitted for review. Nothing is provisioned until the merge request is merged."}}
```

```json
{"ucp": {"…": "…"},
 "capacity": {"id": "namespace.team-a", "kind": "namespace", "name": "team-a", "owner": "alice",
   "provisioner": "terraform", "phase": "provisioning", "reason": "executing",
   "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5},
   "conditions": [{"type": "Applied", "status": "False", "reason": "executing",
                   "message": "pipeline 12 is running", "source": "gitlab"}],
   "resources": [{"kind": "Namespace", "name": "a2p-ns-team-a", "state": "absent"}],
   "change": {"number": 7, "action": "create", "state": "merged", "plan": "passed", "url": "…",
              "submitted_at": "…", "merged_at": "…"},
   "observed_at": "…"}}
```

A resource's `state` is `matching`, `different`, `absent` or `unknown`. `mergeability` is
present on an open change: `mergeable`, `needs_rebase`, `conflict`, `checking` or `blocked`.

Both outcomes and errors follow UCP's REST binding: an understood request that cannot be
satisfied is 200 with `ucp.status` `error`. It surprises a reader used to plain HTTP, but an
agent that speaks UCP expects it, and a client can test one field for every operation.

### Identity

- **Agents get tokens of a2p, not of GitLab.** Passing GitLab tokens through would give a
  better author, but each agent could then write to any branch and skip the policy. The agent
  is the commit's author, under the reserved domain `a2p.invalid`, and named in the record;
  the committer is the server.
- **The server's GitLab token is fine-grained** (ADR-0007), 30 days, made with its account by
  `scripts/a2p.sh setup`, which also makes a Kubernetes token for the service account
  `a2p/server` (24 hours), a certificate and an example configuration under
  `~/.config/a2p/serve/`. Running it again rotates them.
- **`create commits` also lets the token commit to another unprotected branch.** GitLab has
  no finer permission. The code never does, and nothing is applied from such a branch.

### UCP

Capacity is not commerce: no `dev.ucp.*` capability fits, and UCP requires custom ones to use
their own namespace. `chussenot.github.io` is a registrable domain under the public suffix
`github.io`, which UCP asks for. `payment_handlers` is required and stays empty. The profiles
of agents are registered beforehand, which UCP recommends and which removes the risk of being
made to fetch arbitrary addresses. The capability's own version is `2026-12-24`.

One deviation is known: GitHub Pages serves files with `max-age=600` and no `public`, while
UCP requires `public` on published schemas. The reference page says so.

### Terraform reads one JSON file per Capacity

`fileset` and `jsondecode` turn `capacity/*.json` into entries merged with the existing
variable. JSON is written by Go's standard library; editing the HCL of `capacity.tf` would
need a library and make every request touch the same lines. A `precondition` rejects a file
with other keys.

### Testing

| Level | Proves | How |
|---|---|---|
| Unit | the phase table, ids, limits, records, `UCP-Agent` | table tests |
| Contract | operations, errors, retries, only two writes | `httptest` stand-ins for GitLab and Kubernetes; not proof of integration |
| Schema | the profile and each answer | the answers of the contract tests, checked by `jsonschema` against UCP's official schemas of the tag `v2026-08-25` (copied to test data) and ours |
| UCP | discovery | the `core` tests of the official conformance suite, at a pinned commit, in the end-to-end run |
| End to end | everything, on kind | `scripts/e2e.sh terraform`: the binary, the cluster's GitLab, real pipelines |

`scripts/e2e.sh` acts as the owner with the administrator's token. It works on a project of
its own: it renames `root/a2p`, creates it again from the commit under test, and at the end
puts the first one back and keeps the other under a dated name. History is neither rewritten
nor polluted. It is not part of `mise run check`, which has no cluster.

## Risks / Trade-offs

- [Every read costs about eight upstream calls] → acceptable for tens of agents; the profile
  is the only thing cached.
- [The owner is a bottleneck by design] → the receipt says so; `requested` is explicit.
- [An unmerged request blocks its Capacity] → only the owner can close it; the outcome names
  the merge request.
- [A malformed file on `main` stops the plan of all of Terraform] → the server cannot write
  one; the merge request's plan shows it if somebody else does.
- [GitLab's fine-grained tokens are recent] → the end-to-end test asserts the refusals, so a
  change of behaviour fails it.
- [Merging a release destroys what is in the namespace] → the merge request's title and text
  say so.

## Migration Plan

Additive. `a2p serve` is off until somebody runs it. To go back: stop the process, merge the
release of its Capacities, revert the change.
