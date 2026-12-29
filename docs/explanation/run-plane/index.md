---
title: "Study: control plane and run plane"
description: What a2p is today, how it becomes a control plane with replaceable execution modules for Kubernetes, AWS and GCP, what was decided, and what is not proven yet.
audience: contributors, maintainers
---

# Study: control plane and run plane

Written on 2026-12-28 from `main` at `fc5dc02`. It precedes every change of the code; the boundary that it finds missing
is there [since phase A](../control-plane.md#two-planes). What it decides is in
[ADR-0018](../decisions/0018-execution-modules.md) to [ADR-0023](../decisions/0023-engine-neutral-capability.md), what it asks for is specified in
`openspec/changes/`, and the work is a graph of beads.

> Agents request Capacity. The control plane manages Capacity. The run plane executes Capacity. Engines and cloud providers are
> replaceable modules, not the architecture.

## The answer in short

1. **The separation mostly exists at run time, and is missing in the code.** `a2p serve` writes merge requests and reads; GitLab's runners, Argo CD and Crossplane
   execute. That is already a run plane, and it already keeps every execution credential out of the server. What is missing is a boundary
   *inside the binary*: the type `capacity.Kind` holds the functional contract and the file format of its engine, and the server has a table from
   kind to observer.
2. **So: extract, do not rewrite.** One contract, `runplane.Module`: describe, render the desired state, read it back, say how to connect, observe. Three modules
   behind it: Terraform, Crossplane, Argo CD. About 800 lines move; the published API, the files on `main` and the database stay byte for byte.
3. **There is no `Apply()` in the contract.** A module turns a Capacity into a file, the control plane delivers it by merge request, an engine converges on
   `main`. This one shape fits a finite Terraform apply and an endless Crossplane reconciliation, needs no credential, and keeps review, audit
   and recovery as they are. No scheduler and no worker of our own: the engines are the workers.
4. **AWS and GCP add no credential to the control plane.** Resources in a cloud are seen through what the engine publishes: Crossplane's objects in the
   cluster, and for Terraform a document that the pipeline writes after each apply and each scheduled plan.
5. **Both engines, chosen per offering by the operator.** Recommended: Crossplane for what is small, numerous and must stay as asked (buckets, queues, access
   grants); Terraform for what is few, slow to make and dangerous to lose (managed databases). [The matrix](clouds.md#terraform-or-crossplane).
6. **Two new concepts, no more.** A *placement*, a cloud account or project and a region, or a cluster, which policy opens to an agent and which the agent never names; and an *offering*, which
   is a plan of a kind, bound by configuration to a module and to placements.
7. **A workload uses its own identity in a cloud**, never a key. That is a second way to connect, beside today's attachments: the kind `access`.

## What to do with what exists

| Verdict | What |
|---|---|
| **Keep** | Registry and outbox, idempotency, audit, identity, policies, negotiation of versions, the two GitLab writes, observation by leases, the phase table, attachments, the catalog, Backstage, `capacity`, `store`, `ucp`, `gitlab`, `kube`, `upstream` as packages |
| **Extract** | Out of `internal/capacity`: file formats, paths, chart sources. Out of `internal/server`: `observe.go`, `cache.go`, `group.go`, `attachment.go`, `delivery.go` |
| **Refactor** | The table of kinds becomes data only; what a kind's engine is called is recorded with each Capacity; Terraform gets one state per Capacity |
| **Replace** | The table `observers`; the member `provisioner`, the source of a condition and the list of resources, in version `2027-01-01` of the capability only |
| **Do not build** | A scheduler, a worker of our own, plugins loaded at run time, gRPC modules, a commercial catalog, automatic choice of the cheapest cloud, movement of a Capacity between engines, one "messaging" offering, Compositions, multi-tenant isolation beyond accounts and roles |

## The pages

| Page | Deliverables of the study |
|---|---|
| [Current state](current-state.md) | 1 current architecture and dependency map, 2 limitations and unfinished work |
| [Target architecture](target.md) | 3 control plane and run plane, 4 domain model, 5 modules, 12 data ownership, 15 Go packages |
| [Engines and clouds](clouds.md) | 6 Terraform, 7 Crossplane, 8 Argo CD, 9 AWS and GCP, 10 placement and cloud identity, 11 trust boundaries, 14 decision matrix |
| [Scenarios](scenarios.md) | 13 object storage, PostgreSQL, messaging, workload identity, an existing service |
| [Migration](migration.md) | 16 migration, 17 compatibility, 18 tests, 19 risks and assumptions, 20 phases |

## The eighteen questions

| # | Question | Answer | Where |
|---|---|---|---|
| 1 | Are type and offering distinct? | Yes. The type is the kind, a contract compiled in. The offering is one of its plans, declared by the operator. The agent sees no new noun | [Domain](target.md#the-domain) |
| 2 | Is placement first-class? | Yes, in the domain, the policy, the registry and the path of the file. Never in a request | [Placement](target.md#placement) |
| 3 | Are execution plans persisted? | Not as an object. The decision is recorded with the Capacity; the rendered plan is the file in Git | [Plan](target.md#the-execution-plan) |
| 4 | Is Git the only write path for clouds too? | Yes. It is what keeps cloud credentials out of the server, and what a person approves | [ADR-0018](../decisions/0018-execution-modules.md) |
| 5 | Does Terraform stay in GitLab CI? | Yes, with one state per Capacity and with pipeline and modules out of a branch's reach. Another runner fits behind the same document | [ADR-0020](../decisions/0020-terraform-per-capacity.md) |
| 6 | Is Crossplane the preferred engine for AWS and GCP? | For small, numerous, security-sensitive resources. Not for databases | [Matrix](clouds.md#terraform-or-crossplane) |
| 7 | How is Terraform's state isolated? | One state per Capacity, in a bucket of the placement's own account or project | [Terraform](clouds.md#terraform) |
| 8 | How do ProviderConfigs map to placements? | One namespace and one namespaced ProviderConfig per placement; one cluster per trust domain | [Crossplane](clouds.md#crossplane) |
| 9 | What of a Capacity made of several resources? | One Capacity, one file, one owner; the module lists the resources as evidence | [Evidence](target.md#evidence) |
| 10 | How do modules declare what they do? | A value, `Description`, checked at startup, and one conformance test for all | [Modules](target.md#modules) |
| 11 | How are modules versioned? | By the format of the file they write, recorded with each Capacity. A module reads every format it ever wrote | [Versions](target.md#versions) |
| 12 | Static, configured or dynamic registry? | Modules compiled in; offerings and placements configured; nothing dynamic | [ADR-0018](../decisions/0018-execution-modules.md) |
| 13 | What stays in the database? | What it has today, and the decision: module, format, placement, settings | [Data](target.md#who-owns-which-fact) |
| 14 | How is observation apart from reconciliation? | The engine reconciles, its module reads, the control plane decides the phase. Evidence has its own date | [Evidence](target.md#evidence) |
| 15 | How do cloud identities reach workloads? | The cloud trusts the cluster's issuer; a grant names the ServiceAccount | [ADR-0022](../decisions/0022-cloud-identities.md) |
| 16 | What stays compatible? | Versions `2026-12-24` and `2026-12-25` whole, the files on `main`, keys, records, commands | [Compatibility](migration.md#what-stays-compatible) |
| 17 | Which kinds move first? | Those with one instance of their engine: `cache` and services, then `gitlab-group`, then `namespace`. All in phase A, without a visible difference | [Phases](migration.md#phases) |
| 18 | What stays with Argo CD? | Everything that runs in a cluster, and the delivery of Crossplane's objects | [Argo CD](clouds.md#argo-cd) |
