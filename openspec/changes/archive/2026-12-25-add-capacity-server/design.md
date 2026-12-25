# Design

## Context

See proposal.md for why. The data model, the write path and the ACP boundary are decided in
[ADR-0006](../../../../docs/explanation/decisions/0006-capacity-model.md),
[ADR-0007](../../../../docs/explanation/decisions/0007-git-only-writes.md) and
[ADR-0008](../../../../docs/explanation/decisions/0008-acp-boundary.md). What follows was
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
| `internal/upstream` | the transport of the two above: read and create only, and the sorting of failures | both |
| `internal/ucp` | the profile, `UCP-Agent`, resolution, negotiation, envelopes | Capacity's rules |
| `internal/server` | configuration, routes, authentication, orchestration, logs | |

No other method than GET and POST exists below them, and `TestOnlyWrites` counts the two POSTs. Kubernetes and GitLab are called with
`net/http`: a client library would bring dozens of modules for four calls.

### The phase is a pure function

The server gathers facts, then calls one function without input or output. First match wins:

| # | On `main` | Facts | Phase, reason |
|---|---|---|---|
| 1 | no | no change of the server names it | outcome `not_found` |
| 2 | no | the latest change is a `create` and open | `requested`, `awaiting_merge` |
| 3 | no | the latest change is a `create` and closed | `rejected`, `closed_without_merge` |
| 4 | no | a resource could not be read | `unknown`, `<source>_unavailable` |
| 5 | no | no resource exists, execution succeeded | `released`, `resources_gone` |
| 6 | no | no resource exists | `releasing`, reason of the execution |
| 7 | no | a resource exists, execution failed or canceled | `failed`, `release_failed` |
| 8 | no | a resource exists, execution succeeded | `releasing`, `awaiting_provider` |
| 9 | no | a resource exists | `releasing`, reason of the execution |
| 10 | yes | a resource could not be read | `unknown`, `<source>_unavailable` |
| 11 | yes | all match and work | `ready`, `observed` |
| 12 | yes | all match, the provider reports an error | `degraded`, `provider_error` |
| 13 | yes | all match | `reconciling`, `awaiting_provider` |
| 14 | yes | execution waiting | `provisioning`, `awaiting_execution` |
| 15 | yes | execution running | `provisioning`, `executing` |
| 16 | yes | execution failed, some match | `failed`, `partially_applied` |
| 17 | yes | execution failed or canceled | `failed`, `execution_failed` or `execution_canceled` |
| 18 | yes | execution succeeded | `drifted`, `differs_from_main` |
| 19 | yes | execution cannot be known | `unknown`, `execution_unknown` |

The execution has one state: waiting (`awaiting_execution`), running (`executing`), succeeded
(`executed`), failed (`execution_failed`), canceled (`execution_canceled`) or not known
(`execution_unknown`).

`<source>_unavailable` names the API that was asked for the resources: `kubernetes_unavailable`
for every kind. The source of `Accepted` is `gitlab`. That of `Applied` is `gitlab` for
`namespace` and `argocd` for the two others; that of `Available` is `kubernetes`, `crossplane`
and `argocd` for `namespace`, `gitlab-group` and `cache`.

Rows 4 to 9 are reached only when something of the Capacity was merged and its file is gone,
through a release or by the owner's hand. Row 6 is not `released`, because an execution that
is still queued could create the resource.

**The facts are read in this order**: merge requests, file, accepted revision, execution, then
resources. A merge between the first two is then seen as an open change of a file on `main`,
never as a release; an execution that ends between the last two gives `provisioning` or
`ready`, never `drifted`.

`partially_applied` means that some resource matches: after a failed change it can be one that
the change did not concern.

`Accepted` is `True` for "On `main`: yes" (`on_main`), otherwise `False` (`not_on_main`).
`Applied` is `True` when the execution succeeded (`executed`), `Unknown` when it is not known
(`execution_unknown`), otherwise `False` with its reason. In rows 2 and 3 no execution is read,
and `Applied` is `False` with the reason of the phase. `Available` is `True` in `ready`,
`Unknown` when a resource could not be read, otherwise `False`, with the reason of the phase.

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

The accepted revision is the last commit of `main` that touched the Capacity's file, whoever
made it, for a creation, a change and a removal alike. GitLab lists it with
`repository/commits?path=…&ref_name=main`, but git leaves out of such a list what a merge made
invisible: a file created and removed on one side of a merge has no commit at all. So the
latest merged merge request of the Capacity counts too, by its `squash_commit_sha` if it has
one and its `sha` otherwise: with fast-forward merges that commit is on `main`. Of the two, the
accepted revision is the listed commit if it contains the other, and the other if not.

For Terraform the execution is read from the apply jobs of the pipelines of `main`
whose commit contains the accepted one, `merge_base(pipeline, accepted)` being the accepted
commit. It succeeded when one of them did, since each apply covers all of `main`; otherwise
a job that runs counts before one that waits, and one that waits before the newest that
ended. A later pipeline for somebody else's request thus does not
bring back an execution that ended. The walk goes from the newest pipeline to the first
success, or to the first that does not contain the commit. After 20 without an answer the
execution is not known. A push that does not
touch Terraform has no apply job and is passed over.

| Status of the job | Execution | | Status of the merge request's pipeline | Plan |
|---|---|---|---|---|
| no such job, `created`, `waiting_for_resource`, `preparing`, `pending`, `scheduled`, `manual` | waiting | | none, `skipped` | `none` |
| `running`, `canceling` | running | | any other that has not ended | `running` |
| `success` | succeeded | | `success` | `passed` |
| `failed` | failed | | `failed`, `canceled` | `failed` |
| `canceled`, `skipped` | canceled | | | |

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
  O->>G: reads the plan, rebases if needed, merges
  A->>S: GET /capacities/id
  S->>G: change, file, accepted revision, execution
  S->>S: Kubernetes: resources, then the phase
  S-->>A: phase and evidence
```

- **Checks run in this order**, and the first that fails answers: token (401), `UCP-Agent`
  (400), profile binding (403), negotiation, key (400), JSON whose `kind` and `name` are
  strings and whose `parameters` is an object (400 or `invalid_parameters`), a kind that
  exists (403), a well-formed name, unfinished request, replay. Then, for a creation: kind in
  the policy (403), names, types and ranges of the parameters, the policy's limits, own open
  creation (`change_in_progress`), name is free. For a change: ownership, on `main` or else
  `change_in_progress`, `already_released` or `not_found`, kind in the policy, parameters,
  limits, no change. For a release: ownership, on `main` likewise. Last, for all: open change,
  then the limit on open changes. A replay thus still gets its receipt after the policy was
  reduced, and an unfinished request is completed by whoever comes next, even if refused: it
  was accepted when it was made.
- **A name is free** when no file is on `main`, no creation of it is open, by any agent, none
  of its resources exists, and its last accepted revision, if there is one, was executed: the phase
  is then `released` or `rejected`, or there is none. A name released by one agent and given
  to another earlier would hand over the namespace with what is in it.
- **Digests.** Request: SHA-256 of `agent`, a zero byte, and the key. Fingerprint: SHA-256
  of the method, the path and the raw bytes of the body, separated by zero bytes. UCP compares
  raw bytes too, so the same JSON written differently is another request. Both in lower-case
  hexadecimal.
- **The record** is one JSON object: `capacity`, `kind`, `name`, `action`, `agent`,
  `parameters` (absent for a release), `request`, `fingerprint`. The merge request has it in a
  fenced block, the commit in one line of its body. The commit also has the trailers
  `A2P-Capacity`, `A2P-Action`, `A2P-Agent`, `A2P-Request` and `A2P-Fingerprint`.
- **Finding by digest**: `search=<digest>&in=description&author_username=<server>`, then an
  exact comparison of the parsed record. The same with the id for the changes of a Capacity.
  Every page is read.
- **409 on the creation of a merge request**, for any request, means that the branch has one:
  another server finished it. It is read, and the answer is the one its record gives. If two
  open ones ever share both digests, the lowest number is replayed.
- **An unfinished request** is a branch `a2p/<kind>/<name>/<n>` without a merge request, n
  being the next number. It is looked for before the replay: its merge request is created from
  its commit's record. The checks then go on, and find either
  the same request or an open change. A branch whose commit has no valid record is somebody
  else's: 502 `upstream_refused`.
- **The commit is refused with 400** when the branch exists, but also when the file appeared
  or disappeared since the check. The checks are run once more, from the unfinished request
  on, and answer; if they find nothing, the answer is 502.
- **A process-wide lock** goes from the search for an unfinished request to the merge request,
  which makes the key and the limit on open changes exact within one server. Between two
  servers only the guarantee per Capacity holds, by the branch. If two merge requests ever
  share a digest, the one with the same fingerprint is replayed.
- **Ambiguous** is a network error, a time limit or a 5xx on the commit, and any end without a
  merge request once the commit exists. The answer is 503 `outcome_unknown`. Nothing is
  retried by the server: the agent retries with its key, and the rule above finds what was
  done. One exception: a 400 on the merge request, which GitLab gives for a moment when its
  cached list of branches is older than the branch (seen once in some 60 requests, 83 ms after the
  commit). It says that nothing was made, so the server asks again, four times within 8 seconds.
  Other writes wait meanwhile, as they do for any slow answer of GitLab. On a read, 404 is an
  absence where the design expects one, 429 is `upstream_unavailable` and any other 4xx
  `upstream_refused`.
- **No proxy** is used by any of the server's clients, whatever the environment says: the check
  of special-use addresses would see the proxy's instead of the profile's.
- **`change.url`** is `gitlab.url` of the configuration with the path GitLab gives: GitLab's own
  address resolves only inside the cluster.

### Failure and recovery

```mermaid
flowchart TD
  W{Write to GitLab} -->|commit unknown| R1[503 outcome_unknown]
  W -->|merge request unknown| R1
  R1 --> Retry[Agent retries with the same key]
  F{Digest in a merge request?}
  F -->|yes| Receipt[Receipt]
  Retry --> B{Branch without merge request?}
  B -->|yes| MR[Create its merge request] --> F
  B -->|no| F
  F -->|no| W
```

After the merge every recovery belongs to the owner: run the job again, fix `main`, or merge
a new request. The server reports the result, whoever caused it.

### The way back to GitHub

This repository is developed on GitHub, and its `main` goes to GitLab with
`scripts/gitlab.sh push`. Accepted requests are born in GitLab, so without a way back the two
diverge at the first pull request, and a new session, whose GitLab starts empty, loses them.
The owner closes the loop with `scripts/gitlab.sh pull`: it merges GitLab's `main` into the
checked-out branch, by fast-forward when possible, and pushes that branch to GitLab. The
branch goes to GitHub by the usual pull request, whose merge commit keeps the commits, and
`push` is then a fast-forward again. `push` says so when GitLab is ahead.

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
   "conditions": [
     {"type": "Accepted", "status": "True", "reason": "on_main", "message": "…", "source": "gitlab"},
     {"type": "Applied", "status": "False", "reason": "executing", "message": "pipeline 12 is running", "source": "gitlab"},
     {"type": "Available", "status": "False", "reason": "executing", "message": "…", "source": "kubernetes"}],
   "resources": [{"kind": "Namespace", "name": "a2p-ns-team-a", "state": "absent"}],
   "change": {"number": 7, "action": "create", "state": "merged", "plan": "passed", "url": "…",
              "submitted_at": "…", "merged_at": "…"},
   "observed_at": "…"}}
```

`GET /kinds` has `kinds`, `GET /capacities` has `capacities`:

```json
{"kind": "namespace", "description": "…", "provisioner": "terraform",
 "parameters": [{"name": "cpu_millicores", "type": "integer", "required": true,
                 "minimum": 100, "maximum": 1000, "description": "…"}]}
```

```json
{"id": "namespace.team-a", "kind": "namespace", "name": "team-a", "on_main": true,
 "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}
```

The configuration. Optional: `tls` on loopback, `log_level` (`info`), `max_open_changes` (5),
and each `max` (then the kind's own). `max` applies to numbers.

```json
{"listen": "127.0.0.1:8443", "public_url": "https://127.0.0.1:8443",
 "tls": {"certificate_file": "…", "key_file": "…"},
 "gitlab": {"url": "http://…", "project_id": 1, "username": "a2p-server", "token_file": "…"},
 "kubernetes": {"url": "https://…", "ca_file": "…", "token_file": "…"},
 "log_level": "info",
 "agents": [{"name": "alice", "token_sha256": "…", "profile": "https://…",
             "max_open_changes": 5,
             "kinds": {"namespace": {"max": {"cpu_millicores": 1000}}}}]}
```

An agent's name matches `^[a-z][a-z0-9-]{0,38}$`. Codes of the HTTP errors that UCP does not
name: 404 `not_found`, 405 `method_not_allowed`, 413 `body_too_large`, 415
`unsupported_media_type`. A resource's `state` is `matching`, `different`, `absent` or `unknown`. `mergeability` is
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
  `a2p/server`, 30 days too, a certificate and an example configuration under
  `~/.config/a2p/serve/`. Running it again rotates the two tokens and leaves an existing
  certificate and configuration as they are.
- **`create commits` also lets the token commit to another unprotected branch.** GitLab has
  no finer permission. The code never does, and nothing is applied from such a branch. But
  whoever steals the token could change `.gitlab-ci.yml` there and open a merge request: the
  job runs on the plan runner, which reads the cluster except Secrets, and the Terraform
  state. ADR-0005 accepted this for every branch, and ADR-0007 for this token.

### UCP

Capacity is not commerce: no `dev.ucp.*` capability fits, and UCP requires custom ones to use
their own namespace. `chussenot.github.io` is a registrable domain under the public suffix
`github.io`, which UCP asks for. `payment_handlers` is required and stays empty. The profiles
of agents are registered beforehand, which UCP recommends and which removes the risk of being
made to fetch arbitrary addresses. The capability's own version is `2026-12-24`.

Two deviations are known, and the reference page says so. GitHub Pages serves files with
`max-age=600` and no `public`, while UCP requires `public` on published schemas. And plain
HTTP is possible on loopback, while UCP asks for HTTPS everywhere: it is for development.

The Go standard library has no JSON Schema, so the server checks a platform's profile by
hand: a JSON object; `ucp.version` a date; `ucp.services`, `ucp.capabilities` when present and
`ucp.payment_handlers` objects of arrays; each entry with a `version` that is a date; each
service with `transport` and `spec`, and `schema` when the transport is `rest`, `mcp` or
`embedded`; each capability with `spec` and `schema`.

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
| UCP | discovery | the `core` tests of the official conformance suite, at a pinned commit, in the end-to-end run, with `allow_unreachable_urls` for `https://chussenot.github.io/a2p/` until it is published: that rule stays unverified |
| End to end | everything, on kind | `scripts/e2e.sh terraform`: the binary, the cluster's GitLab, real pipelines |

`scripts/e2e.sh` acts as the owner with the administrator's token. It works on a project of
its own: it renames `root/a2p`, creates it again from the commit under test, and at the end
puts the first one back and keeps the other under a dated name. History is neither rewritten
nor polluted. The cluster, Terraform's state and the runners are shared all the same: the
first apply of a commit without somebody's Capacity would destroy it. The run therefore
refuses to start when GitLab's `main`, the served checkout or the cluster has any, and ends,
whatever happened, with a pipeline of the first project's `main`, which removes what a broken
run left. It is not part of `mise run check`, which has no cluster. The agent's profile is
served on loopback with a certificate the server trusts through `SSL_CERT_FILE`.

## Risks / Trade-offs

- [Every read costs about eight upstream calls] → acceptable for tens of agents; the profile
  is the only thing cached.
- [GitLab allows an account 30 searches a minute, and every read is one] → an end-to-end run
  got 429 while one agent waited. `scripts/a2p.sh setup` puts the server's account on GitLab's
  allowlist, which needs an administrator. Without one, as on gitlab.com, the server would need
  an index of the merge requests in memory, kept current by `updated_after`: not built, since it
  can be stale and the server has no other state.
- [The owner is a bottleneck by design] → the receipt says so; `requested` is explicit.
- [GitLab can make two merge requests of one branch when two servers ask at the same instant] →
  they are one change for the server, and to merge one merges both. If the second made is the one
  that answered 201, a later replay gives the number of the first.
- [An unmerged request blocks its Capacity] → only the owner can close it; the outcome names
  the merge request.
- [A malformed file on `main` stops the plan of all of Terraform] → the server cannot write
  one; the merge request's plan shows it if somebody else does. The server logs such a file,
  leaves it out of the lists, and knows no owner for it, so its Capacity is `not_found`.
- [GitLab's fine-grained tokens are recent] → the end-to-end test asserts the refusals, so a
  change of behaviour fails it.
- [Merging a release destroys what is in the namespace] → the merge request's title and text
  say so.

## Migration Plan

Additive. `a2p serve` is off until somebody runs it. To go back: stop the process, merge the
release of its Capacities, revert the change.
