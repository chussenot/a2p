# Design

## What stays

`capacity.Decide`, the adapters of the three providers and the evidence they read do not change. The observer calls what
`GET` calls today and stores the result; `GET` reads it. GitLab and Kubernetes remain the authority: the stored state is a copy
with a date, and no decision to write rests on it alone (`add-request-registry`, step 4).

## Data

New columns of `capacity`: `phase`, `reason`, `observation` (jsonb: parameters, on_main, conditions, resources, plan, mergeability,
accepted commit, and `projected`: the conditions that follow of a later merge or end), `observed_at`, `phase_since`, `next_observation_at`, `observation_lease_until`, `observation_number`,
`observation_failures`, `observation_error`.

Whoever changes what a Capacity is without observing it writes its projection in the same transaction:

| Act | Phase |
|---|---|
| a creation is accepted, or reopened | `requested`, not on `main` |
| a creation is rejected | `rejected`, and the Capacity ends |
| the merge of any request is recorded, by the follower or by a delivery that finds it merged | `provisioning`, or `releasing` for a release, with the reason `awaiting_execution`; the parameters, `on_main`, the conditions, the resources and `observed_at` stay as last seen: an answer has the projected conditions, one that is stale and the next observation compare with those that were seen. An import records a merge in the same way. Not when an observation saw the merge first (`main` has the parameters of the request, or no file after a release), and not when nobody has looked yet |
| another Capacity takes the name without a look (a creation that was opened again, or an import) | `released`, reason `place_taken`, for good: `Applied` and `Available` are `Unknown` with that reason, no resource is given, and no request is concluded |
| a creation becomes `not_submitted` | none: the Capacity ends and is `not_found`, as if it had never been asked for |
| imported, revived after its end, or older than this change | `unknown`, reason `not_observed`, dated by its creation; due at once, once even when it has ended: its phase is then that of its end, and nothing is read but its merge request, since the name can be another's. An agent that asked for the name ended it: its server had found no file, no resource and an executed removal. Before the first look the parameters are those of the latest request, or those that `main` had before it when it is a change that is not merged |

What the role of the server writes stays within bounds that the database checks (times are finite, the two counters have a limit), and an observer passes over a Capacity that has
reached them: no row can stop the others.

So `change.state` is never `merged` beside the `ready` of before. An answer reads the Capacity and its requests in one snapshot (`REPEATABLE READ`), or a merge between the two
queries would show just that.

`change` in an answer is the latest request that has a merge request, and is absent when none has: the schema has no other form. Its number is the one of the receipt, also when the
request has a second merge request. Until it was
observed, its `plan` is `none` and its `mergeability` `checking`.

## The loop

```mermaid
flowchart LR
    D[(database)] -- "due, lease 60 s, SKIP LOCKED" --> O[observer: 4 at a time per server]
    O -- "file, commit, pipelines, open merge request" --> G[GitLab]
    O -- "get" --> K["Kubernetes: Argo CD, Crossplane, resources"]
    O -- "phase, conditions, events, next time: one transaction" --> D
    F[follower] -- "merged: due now" --> D
    A[agent GET] -- "own rows only" --> D
```

- **When.** After an observation, the next is due after a tenth of the time since the last change (of the phase or of a request), at
  least 5 and at most 60 seconds. What was just merged is seen every 5 seconds; what has been quiet for 10 minutes, every minute.
  A decision seen by the follower makes it due at once.
- **Who.** Any server takes what is due with a lease of 60 seconds, does the work within 45, and writes only if
  `observation_number` is still the one it took and the lease has not ended. An older observation can never replace a newer one, and one server that stood still does not record as of now what it
  read long ago.
- **In which order.** First the latest request from the database, then the file on `main`, the execution, the resources, and at last its merge request, for the plan, the mergeability and
  whether it was merged meanwhile. When that request has changed by the time of
  writing, the observation is dropped and the Capacity is due again at once. Otherwise a merge between two reads would look like a release.
- **Which merge.** When the last commit of the file is not that of the latest merged request, nor one that was seen before, GitLab is asked with which merge request it came
  (`/repository/commits/:sha/merge_requests`). One of the server that is not closed, and that the registry does not have as merged, is an unrecorded merge: any rejected request can have been
  opened again. So is the latest merge request when GitLab says `merged` or `locked` (the commit is on `main` already) and the registry does not. An unrecorded merge concludes nothing, ends
  nothing and is no change by hand; the follower records it within seconds, or an import does when the registry lacks the request.
- **When a provider does not answer.** Its condition is `Unknown` and the phase follows the existing rules. That is an observation. After a first call that Kubernetes did not
  answer the others are not made: each costs up to 10 seconds, in which the others wait. A refusal is an answer.
- **When GitLab does not answer**, or the observation cannot be completed: nothing replaces the last one; `observation_failures` and
  `observation_error` are set, and the next is due after 5, 10, 20, 40, then 60 seconds. When GitLab has neither the file nor a merge request, it must answer one call about `main`: a token that lost the
  project gets 404 for everything.
- **After the end.** `released` ends the Capacity only when its latest request was neither `queued` nor `submitted` when the observation started, and no unrecorded merge was seen: a release that was merged, or a
  file that the owner took off `main` by hand. Until the follower has recorded the merge of a release, the phase can be `released` and the Capacity still lives, so that the request is concluded too. An ended Capacity is not observed any more
  and keeps its last state; only when the merge of its release is recorded after its end it is due once more, to conclude that.

## Freshness

`observed_at` is the time the observation started. When it is more than 3 minutes ago and the Capacity lives, the answer has the phase
`unknown` with the reason `observation_stale`, and each condition is `Unknown` with that reason and a message with its last status
and time; parameters, change and resources stay as last seen. A list has no phase and no age: it is as last seen. Three minutes are two missed observations at the slowest.

## Concluding a request

In the transaction of an observation that started after the merge was recorded:

| Phase seen | The latest merged request |
|---|---|
| `ready` after a creation or a change; `released` after a release | `succeeded` |
| `failed` | `failed`, with the phase's reason |
| anything else | stays `merged` (or `failed`) |
| any, while GitLab has a merge that the registry does not know yet | stays: whose execution was seen is not sure |

`failed` becomes `succeeded` when a later observation says so. A later merge makes the earlier ones `superseded` (the follower).
For a kind that Terraform provides, the pipeline whose job was the evidence is recorded with the request.

## Events

What was seen became of what was merged: an event of an observation belongs to the latest merged request, and to the latest one only when none was merged.

| Type | Category | When |
|---|---|---|
| `capacity.observed` | provider_observation | the status or reason of a condition, or the state of a resource, differs from the last observation (a message alone does not count: it names the newest pipeline); source: the provider, with one event for each |
| `desired_state.changed` | gitlab_observation | the file on `main` has a commit that came with no merge request of the server: somebody changed it by hand. One event for each such commit that was seen |
| `capacity.phase_changed` | lifecycle | the phase or its reason differs |
| `request.succeeded`, `request.failed`, `request.superseded` | lifecycle | see above |

Messages of providers go into `data` as the API already gives them to the agent, cut at 1000 characters. An event is written on a change only: a
Capacity that is `ready` for a month adds none.

## Load

A settled Capacity costs one observation a minute, 5 to 7 calls: to GitLab the file, its last commit, its merge request and, for Terraform, the list of pipelines; to Kubernetes 3 for a
namespace, 2 for a group and 3 for a cache. What cannot change is asked once and kept in the memory of the server, 10,000 answers of each: whether a commit contains another, and how the job of a pipeline
that has finished ended, or that there is none. A job that is run again changes the pipeline's `updated_at`, and is asked for again. So a new pipeline on `main` costs each server 1 call, and 1 more for each
namespace; one that runs costs 1 for each observation of a namespace. The first observation after a start costs up to 40 more, for 20 pipelines. A new commit that the registry does not explain costs 1. 100 of them: 2 observations a second. One server does 4 at a time, so
it keeps up with several hundred. A comment in the code states the limit, and what comes next (skipping GitLab while the head of `main` is the same).

## Failure

| Case | Answer to `GET` | Recovery |
|---|---|---|
| GitLab down | last observation, then `unknown` after 3 minutes | within 60 s |
| Kubernetes down | `unknown`, `kubernetes_unavailable`, with the desired state | within 60 s |
| The token lost the project | as when GitLab is down | within 60 s |
| Database down | 503 | at once |
| Every server down | none; the next start observes everything due | within 60 s |
| One of two servers killed | unchanged | its leases end after 60 s |

## Migration

Columns only, nullable. The first start observes every living Capacity.

## Tests

Contract tests per scenario on fake upstreams with a clock; the calls made by 200 reads are counted (none). End to end, `scripts/e2e.sh observe`.

## Documentation

`capacity-api.md` (freshness, `observation_stale`), `request-capacity.md` (how often to ask), the explanation page of
`add-capacity-history`.
