---
title: Current state
description: What a2p does and how its code depends on its engines, what was never proven, which inconsistencies were found, and what is only true on the local cluster.
audience: contributors, maintainers
---

# Current state

Read from `main` at `fc5dc02` (2026-12-28): 17 ADRs, 24 specifications, 17 archived changes, 10,242 lines of Go beside 21,406 of tests, 133 beads. Nothing here rests
on a former report.

## How it works

The [explanation of the control plane](../control-plane.md) is accurate. The agent speaks UCP to `a2p serve`, which records a request in
PostgreSQL, delivers it as one commit and one merge request, follows the decision, and observes the result. GitLab CI runs Terraform; Argo CD applies `main`, and with it
Crossplane's objects.

### Dependencies between packages

```mermaid
flowchart TD
    cmd[cmd/a2p] --> server & store & capacity
    server[server<br>3,426 lines] --> capacity & store & ucp & gitlab & kube & upstream
    store[store<br>3,367] --> capacity
    gitlab[gitlab<br>429] --> upstream
    kube[kube<br>48] --> upstream
    capacity[capacity<br>1,448]
    ucp[ucp<br>463]
    upstream[upstream<br>130]
```

There is no cycle, `capacity` imports nothing, and `ucp` and the two clients know nothing of the domain. The direction of the imports is right.
The knowledge is not where the imports suggest:

| Where | What it knows | Evidence |
|---|---|---|
| `internal/capacity/kind.go` | Crossplane's `Group`, Argo CD's `Application` and `SyncRetry`, chart values, `http://gitlab.gitlab.svc/root/a2p.git`, `main`, `argocd`, `https://kubernetes.default.svc`, `ClusterProviderConfig` | 223 of its 644 lines, from `GroupNamespace` on |
| `internal/capacity.Kind` | Both the contract (`Name`, `Since`, `Parameters`, `Attachable`, `Loss`) and the execution (`Provisioner`, `Executes`, `Provides`, `directory`, `render`, `parse`, `connection`) | one struct |
| `internal/server/observe.go` | `var observers = map[string]observer{…}`, by the name of each kind; the name of a GitLab job as a constant | a kind without an entry would panic at its first observation |
| `internal/server` | `cache.go`, `group.go`, `attachment.go`, `delivery.go`: what Argo CD and Crossplane say, and how to judge it | 579 lines with `observe.go` |
| `internal/store` | The sources of the conditions, by `capacity.Lookup`, in four places | `observe.go:381`, `:419`, `:434`, `:450` |
| `internal/server/server.go` | Builds the clients of one GitLab project and one cluster itself | `New` |

`capacity.Lookup`, `Kinds` and `ParseID` read a package variable from 20 places outside the package. It is filled in `init()`, because the validation of an attachment refers to the
table it is part of, and tests add to it with `capacity.Add`, which keeps them from running side by side.

### What a new kind costs today

`mysql` came after `redis` and `postgresql`. Its Go is 24 lines, a line in two tables and a description. Another 232 are its chart and the commands of its attachment, and 264 its tests in Go. For a
fourth service on Argo CD the present structure is **cheap**. It is a kind on another engine, a second engine for one kind, or a second place, that has no way in: path, format and
observer hang on the name of the kind.

## What works and must stay

| Guarantee | How it is kept | Proven by |
|---|---|---|
| A request is never lost or doubled | The row is the outbox; branch and merge request are found again by the request's id | `recovery` |
| Nothing exists that nobody accepted | Two kinds of write, limited by GitLab and not only by code; `TestOnlyWrites` | `agents`, every scenario |
| `ready` rests on evidence | Execution and resources are read after the file, in one observation; no guess when a system is silent | `observe` |
| An agent sees its own only | The registry owns the owner; a file with another id belongs to nobody | `agents`, `attribution` |
| The server has no secret of a service | No right on Secrets; a job in the cluster makes the password | `redis` … `kafka` |
| A client gets only what its version has | Closed schemas, one directory per version | contract tests against the published files |
| Losing the database loses no resource | `a2p registry import` rebuilds it from Git | `recovery`, `attribution` |

## Unfinished work

**Not implemented**

| What | State |
|---|---|
| `a2p-xrn`: an agent of an earlier version could name an attachable kind of a later one | Was harmless while all versions had the same attachable kinds. Corrected with `add-engine-neutral-capability`: such a service is refused like one of no kind |
| Backups, replication and upgrades of the services | Deliberately absent, and said in the description of every kind |
| Metrics | None: the server has JSON logs, `/healthz` and `/readyz`, no `/metrics`, no trace |

**Implemented, not proven.** On 2026-12-28 the owner closed `a2p-7cs`, seven epics and their tasks without a complete run: `scripts/e2e.sh all` has never ended with 0 since
the services exist. The scenarios below had not run since the last correction of what they cover. They were started again for this study, at `fc5dc02`:

| Scenarios | Result at `fc5dc02` |
|---|---|
| `redis` | Passed, 170 checks |
| `kafka` | Passed, 155 |
| `recovery` | Passed, 106 |
| `observe` | Passed, 57 |
| `gitops`, `attribution` | **Failed** after 31 checks, for a fault of the server: when GitLab's pod is replaced, it can keep a connection that leads to somebody else, and then every call is refused until a restart (`a2p-4ph`) |
| `terraform`, `crossplane`, `argocd`, `agents` | Passed, 177 |
| `postgresql` | Passed, 163 |
| `mysql` | Passed, 163 |
| `rabbitmq` | Passed, 153 |
| `catalog`, `backstage` | Passed, 86 |

So the baseline is not whole: `gitops` and `attribution` have to pass with the correction of `a2p-4ph`, and `upgrade`, which is new, has its own run.

**Waiting for the owner**: protection of `main` on GitHub and the removal of the branch `improve/probe` (`a2p-lpa`), GitHub Pages (`a2p-2yv`).

## Inconsistencies found

| Where | What | What becomes of it |
|---|---|---|
| ADR-0006 and the API | "What the agent needs, not how it is made", yet `2026-12-24` and `2026-12-25` *require* `provisioner` (`terraform`, `crossplane`, `argocd`) and name a source and Kubernetes objects in every answer | Kept in those versions; gone from `2027-01-01` |
| ADR-0007 | It says that a stolen token can run a job on the plan runner, and that a second repository would close it "at a price" | The price is due before a plan holds a cloud role: [ADR-0020](../decisions/0020-terraform-per-capacity.md). Paid with `run-terraform-per-capacity` |
| `providing-resources.md` | "Each kind of capacity uses one of them" | Corrected with `add-offerings-and-placements`: an offering chooses the engine, and a Capacity has one |
| `server/config.go` | Its first lines say that GitLab and Kubernetes "are read for each call"; since the observer they are not | Corrected in phase A |
| `Parse` compares a file with what `Render` gives *now* | Any change of a format, even of the address of the repository, makes every existing file "not a file a2p writes" | [Versions of a format](target.md#versions) |
| `terraform/platform/capacity.tf` | One malformed file fails the apply of every agent | [One state per Capacity](../decisions/0020-terraform-per-capacity.md), since `run-terraform-per-capacity`, for what comes from an offering |

## True on the local cluster only

| Assumption | Why it does not carry over |
|---|---|
| Code, platform and desired state are one repository, `root/a2p`, over plain HTTP | Whoever can write one could write the others. The desired state needs a project of its own |
| Charts are read from `main` | A change of a chart reaches every instance at once |
| Argo CD's project `default` | It allows any object in any namespace of any cluster. What agents requested in the placement `local` is still in it. A declared placement has an `AppProject` that lists what it may install |
| One cluster, `kubernetes.default.svc` | Argo CD's other destinations are not modelled. They still are not: since [ADR-0025](../decisions/0025-several-clusters.md) a2p reads several clusters, and each has an Argo CD of its own |
| NetworkPolicy has no effect | Here a password is the only protection. A real cluster must have it, and the charts must then ship policies |
| The storage class does not enforce sizes | One full service can stop a node |
| GitLab, PostgreSQL and every service run as one pod | No statement about availability can be made |
| Jobs have no outbound network; images are loaded into the node | A cloud provider needs egress to its API, and only there |
| Terraform's state is a Secret of the cluster it describes | Wrong for a cloud: the state must outlive the cluster |
| GitLab's issuer is unreachable from outside | AWS and GCP must be able to verify its tokens |
| Four observers, five to seven calls each | Enough for several hundred Capacities a minute, by the comment in `observer.go`; not measured |

## Risks of the migration

1. **The files on `main` are an interface.** Moving `Render` may not change a byte, or every Capacity becomes `degraded` or unreadable. Golden files are written *before* the move.
2. **Messages are part of the behaviour.** The scenarios compare some of them, and agents read all of them.
3. **12,968 lines of tests are inside the package `server`.** Splitting it would touch them all and prove nothing: it stays one package.
4. **A baseline that was never whole.** A regression could be mistaken for an old fault. Hence the runs above, before the first line moves.
