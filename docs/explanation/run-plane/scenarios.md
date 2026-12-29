---
title: Scenarios
description: Object storage on AWS and GCP, a managed PostgreSQL, messaging, the identity of a workload and an existing Redis, each from the agent's request to its release and its failures.
audience: contributors, maintainers
---

# Scenarios

They try the architecture on needs that a media company plausibly has. **No requirement of Believe is known to this repository**: what is assumed is marked ⚠ and listed in
[Risks](migration.md#risks-and-assumptions) with who can answer it.

| | Kind | Offering | Placement | Engine and module | Connects by |
|---|---|---|---|---|---|
| A | `object-storage` | `standard` | `aws-dev-eu` ⚠ | Crossplane, or Terraform; AWS | `access` |
| B | `object-storage` | `gcs-standard` | `gcp-dev-eu` ⚠ | Crossplane, or Terraform; GCP | `access` |
| C | `postgresql` | `managed-small`, `managed-ha` | either | Terraform; AWS or GCP | `attachment` |
| D | not one kind | | | | |
| E | `access` | | that of its service | the service's | |
| F | `redis`, `postgresql` | `small`, `medium` | `local` | Argo CD | `attachment` |

## A. Object storage on AWS

**The request** says nothing of AWS:

```json
{"kind": "object-storage", "name": "stems", "parameters": {"plan": "standard"}}
```

**The kind** promises: a private place for objects, encrypted at rest, that no public request can read; its interface; that a release is refused by the provider while objects are in it.
**The offering** `standard` promises: the S3 interface, former versions kept for 30 days ⚠, data in the European Union ⚠, no backup elsewhere.

```mermaid
sequenceDiagram
    participant A as Agent
    participant S as a2p serve
    participant G as GitLab
    participant E as Crossplane or Terraform
    participant W as AWS
    A->>S: request stems, plan standard
    S->>S: policy: kind, plan, placement aws-dev-eu
    S->>G: one file, one merge request
    G->>G: a person merges
    G->>E: main
    E->>W: bucket, encryption, versions, public access block, ownership, lifecycle
    S->>E: evidence: six resources match
    S-->>A: ready: interface s3, bucket, region
    A->>S: access: stems for the ServiceAccount encoder of namespace team-a, read-write
    E->>W: role for that ServiceAccount, policy on that bucket
    S-->>A: ready: role to use
```

| Aspect | Decision |
|---|---|
| Owner of the bucket | The placement's account. Tags carry owner, Capacity, request |
| Name | `a2p-os-stems-3f9a1c20b7e4`: the end is a part of the Capacity's `uid`. A later `stems` never finds the data of this one, and a bucket that somebody else made under this name is not used |
| TLS | A condition in the policy of each role that is granted. No bucket policy: the engine's role has no right to write one, because it could open the data with it |
| Encryption | SSE-S3. A key of our own is a setting ⚠, with the account's administrator |
| Network | No restriction to a VPC by default; a setting when the placement has an endpoint ⚠ |
| Change | Another expiry of former versions is a change of the plan by the operator, not of the agent. The agent can change nothing: `plan` is immutable |
| Release | A person merges. An empty bucket is deleted. One with objects, or with former versions, is refused by S3, and the Capacity is `failed` with the reason `release_failed`; its protection and its expiry stay. The agent deletes its objects before it releases its access; versions end after the days of the plan, and then the release ends by itself. Otherwise the platform empties it, by a procedure |
| Evidence | Crossplane: the conditions of six managed resources, live. Terraform: six resources in `evidence/<uid>.json`, at most as old as the schedule allows |

| Failure | What is seen | Way back |
|---|---|---|
| The role may not create it | `failed` or `degraded`, with the provider's message | The platform corrects the role; the engine tries again |
| Someone opens public access | Crossplane closes it within minutes. Terraform: `drifted` at the next plan | None, or the owner runs the pipeline |
| Deleted by hand | Crossplane makes an empty one, **which hides a loss**: the event says that the resource was made again. Terraform: `drifted`, `absent`, and an apply does not make it again | Restore is not possible. The agent releases it and requests another |
| The account is unreachable | Crossplane: `degraded`. Terraform: the evidence ages, then `unknown` | None needed |

## B. Object storage on GCP

The same request with `"plan": "gcs-standard"`. What is common is real: a private, encrypted, versioned place with expiry, granted to one ServiceAccount, not deletable while full. What is not:

| | AWS | GCP |
|---|---|---|
| Interface | `s3` | `gcs`. A stock S3 client cannot use a federated identity there: it needs an HMAC key |
| Deleted objects | A version, which a workload cannot delete | Kept 7 days by default, and billed; the plan sets it, 7 at least, because a writer can delete versions |
| Without TLS | Refused by the policy of the role | Refused by a policy of the organisation, set on the project |
| Public access | Blocked by default since 2023 | Depends on the organisation: set explicitly |
| Region unstated | An error | The multi-region `US`: the module always states one |

So it is **one kind and two offerings that name their interface**, not one offering on two clouds. An agent whose code speaks S3 asks for a plan with that interface; which cloud it is follows, and is said nowhere else.

## C. Managed PostgreSQL

`{"kind": "postgresql", "name": "royalties", "parameters": {"plan": "managed-small"}}`: the kind of today, with a plan that promises more. It is the same kind because the agent gets the same: host, port, database `app`, a user and password in a Secret.

| Aspect | Decision |
|---|---|
| Version | Major version is a setting of the offering, written into the file. An upgrade of the major version is a migration by the operator, not a change |
| Host | Known before the database exists: its name from the order, its domain from the placement. On Cloud SQL the module writes a record into a private zone |
| Size, storage | Settings: class, GiB, a limit for growing by itself, which is then not a drift |
| Backups | 7 days with point-in-time recovery, stated in the plan. Both clouds default to less when made through the API |
| High availability | `managed-ha`: two zones. Another plan, not a parameter |
| Network | Private only, in subnets that the placement names ⚠. The cluster of the consuming namespace must reach them: a fact of the pair of placement and cluster, declared by the operator |
| Administrator's password | Made and rotated by the cloud where it can (RDS and Secrets Manager); on Cloud SQL a write-only argument. Never in the state, in Git or in a2p |
| Attachment | The job of today's attachment, with another way in: it runs in a namespace for jobs of the placement, compares the owner of the database with that of the namespace, reads the administrator's secret with an identity that can read those of a2p's databases there, makes the user, and writes the Secret |
| Rotation | Today's |
| Release | Refused while an attachment names it. Protection against deletion is on, against everything but a release: the job turns it off, then deletes. The backups stay as many days as the plan keeps them, which `remains` says, and the provider removes them. So one mistaken click loses no data |
| Lost | Restore from the backups into a new Capacity, by a procedure |

Terraform is recommended: the plan is worth reading, and 5 to 15 minutes for one agent's database hold up nobody, because each has its own state.

## D. Messaging

| | SQS | SNS | Pub/Sub | RabbitMQ | Kafka |
|---|---|---|---|---|---|
| Delivery | At least once; FIFO removes doubles for 5 minutes | Pushed, then dropped or to a dead-letter queue | At least once; exactly once for pull in one region | At least once, with acknowledgements | The client's choice |
| Order | None, or per group in FIFO | FIFO topics | Per key | Per queue, until a redelivery | Per partition |
| Read again | No | An archive, FIFO only | Seek | Streams only | By offset |
| Consumers | Compete | Each gets all | Per subscription | Compete | Groups |
| Kept | 4 days, at most 14 | Not | 7 days, at most 31 | Until consumed | As configured |

An agent whose code relies on one of these rows breaks on another column. So **there is no kind `messaging`**. `rabbitmq` and `kafka` exist and promise what they are. When a team asks ⚠, `queue` (work shared by competing consumers, at least once, no order, no replay) is a contract that SQS and a
Pub/Sub topic with one subscription both keep, and `topic` (each subscriber gets all) another. Neither is specified now: no need is known. The study only shows that a new kind and a recipe is all it takes.

## E. The identity of a workload

`{"kind": "access", "name": "stems-encoder", "parameters": {"service": "object-storage.stems", "namespace": "team-a", "service_account": "encoder", "role": "read-write"}}`

| | AWS | GCP |
|---|---|---|
| Trust | The account trusts the issuer of the cluster (IRSA's mechanism); the role names one namespace and one ServiceAccount | Workload Identity Federation: the bucket's policy names the principal of one ServiceAccount |
| Another account or project | The issuer is registered in each account of a placement, once | The principal carries the project of its pool, so it can be named from any project |
| Outside EKS and GKE | Works, if the cluster's keys can be read publicly | Works, the keys are uploaded |
| What the pod needs | The role's name, as an environment variable or an annotation of its own ServiceAccount | Nothing on GKE; a configuration without secret elsewhere |
| Lifetime | An hour; the client renews | An hour |
| Release | Policy removed, then the role | Binding removed |

- EKS Pod Identity is the other way on AWS. It needs no annotation, has 5,000 grants per cluster, works on EKS only, and a removed one can live on in a running pod until its credentials end, which the documentation puts at 6 hours at most. IRSA's mechanism works on every cluster, also on that of this repository, so
  the proof can be made here. An EKS-only recipe can follow without a change of the contract.
- **Same names, same identity.** In GKE, a namespace and a ServiceAccount of the same name in another cluster of the project are the same principal. Hence one project per trust domain, and namespaces that a2p names itself, `a2p-ns-…`.
- The control plane checks at acceptance that service and namespace are the agent's, as for an attachment, and refuses to release either while the grant lives. The engine checks the owners again. A namespace that a grant names is given to nobody else; if it happens by hand, the grant is `drifted`.
- a2p does not touch the namespace. The agent makes the ServiceAccount, as it makes its pods.

## F. An existing Redis

`redis.orders`, made in December 2026, after the migration:

| | Before | After |
|---|---|---|
| Request, answers, schemas | `2026-12-25` | The same bytes |
| File | `platform/a2p-redis/orders.json` | The same bytes: format 1 of the module `argocd` |
| Decision | Implied by the kind | Recorded: `argocd`, format 1, `local`. Filled in by a migration of the database |
| Observation | `cacheExecution`, `cacheResources` | The same code, behind `Observe` |
| Attachment, credential, rotation | A chart and a job | Untouched |
| Import from Git | Lists the directory of each kind | Lists the directory of each pair of module, placement and kind; for this one, the same |

Failure and recovery are those that `scripts/e2e.sh redis` already proves, and that scenario, unchanged, is the acceptance test.
