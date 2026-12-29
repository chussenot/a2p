---
title: Migration, proof and risks
description: The phases of the move to the target architecture, what stays compatible, how each layer is tested, and which assumptions somebody has to confirm.
audience: contributors, maintainers
---

# Migration, proof and risks

## Phases

A strangler, not a rewrite: each step ships, and each can be the last one for a while. A step is one OpenSpec change.

| Phase | Change | What is different afterwards | Ends when |
|---|---|---|---|
| A | `separate-run-plane` | Nothing that can be seen. Engines are behind one contract; a kind is data | Golden files identical, no assertion of a test changed, every scenario of `scripts/e2e.sh all` has passed on the merged commit |
| B | `record-executions` | The module and the format of each Capacity are recorded; an execution has an id, a revision and times | `terraform`, `crossplane`, `argocd`, `observe`, `recovery` pass; a database of the former version migrates with its Capacities |
| B | `add-offerings-and-placements` | An operator declares offerings and placements; policies open them; the placement of each Capacity is recorded | A second placement on the local cluster is refused to one agent and given to another |
| B | `run-terraform-per-capacity` | Terraform keeps one state per Capacity and publishes evidence, which has its own age; a branch can run no code | On the local cluster, for new namespaces: two agents apply at once, one fails, the other does not notice; the document and Kubernetes agree |
| B | `add-engine-neutral-capability` | Version `2027-01-01` of the capability, without the engine; closes `a2p-xrn` | Clients of the three versions side by side |
| C | `add-object-storage-on-aws` | The kinds `object-storage` and `access`, by Terraform | [Real proof](#proof) in an AWS account for tests |
| C | `run-crossplane-on-aws` | The same kinds by Crossplane, which then makes new ones | The same steps with each engine give the same answers |
| D | `add-object-storage-on-gcp` | The same kinds on GCP, by both engines | The same proof in a GCP project |
| E | `add-managed-postgresql` | Plans of `postgresql` on RDS and Cloud SQL | The same, with a restore |
| F | `operate-control-plane` | Metrics and alerts, two servers in a cluster, credentials that renew, a limit on Capacities, new versions step by step, a rehearsed restore | A server is killed, a token rotated and a backup restored under load, on the local cluster |
| F | `read-several-clusters` | A placement can be in another cluster, which a2p reads with a token of its own ([ADR-0025](../decisions/0025-several-clusters.md)) | On two local clusters: a service is used in the second one, and one that is silent holds up nothing in the other |
| F | `prepare-production` | Two trust domains, cost by owner, rehearsals by other people, scenarios with teams | A record with evidence or the owner's written acceptance for each line |

Phases A and B, `operate-control-plane` and `read-several-clusters` need nothing from outside. C and D need an account and a project; D waits for C's code, not for its proof. Order inside C: Terraform first, since its credentials exist only in a job, then Crossplane.

### Which kinds move, and in which order

All nine move in phase A, in three commits: `cache`, the services and `attachment` (one recipe, seven times), `gitlab-group`, `namespace`. Only `namespace` changes later, in `run-terraform-per-capacity`: a namespace that exists stays in the shared
state, in format 1, as long as it lives. New ones get a state of their own, in format 2. This is the first kind with two modules, and it proves that mechanism without a cloud.

## What stays compatible

| Interface | Promise |
|---|---|
| Capability `2026-12-24` and `2026-12-25` | Every answer, code and schema. An offering on a cloud reaches a client of these versions only as a new listed value of `plan` of a kind that it has, and `provisioner` then says `terraform` or `crossplane`, as the schema allows |
| Keys and receipts | A key used before the migration gives its receipt |
| Files on `main` | Not rewritten. Format 1 of each module is today's bytes |
| Commits and records | Unchanged; an import reads the old and the new ones |
| Configuration | A file of today starts the server of tomorrow, with the same behaviour |
| Policies | A policy without `placements` has `local` |
| Commands | None changes its arguments or its output, apart from additions |
| Catalog `v1` and Backstage | Unchanged; what is new is `v2`, when somebody needs it |
| Database | Migrations only add, and take no right away. A new column may be empty: the former server does not fill it, and the program says what that means. So the server of the version before goes on working while the new ones start. One that needs a newer schema refuses an older one, as today |

**Way back.** Phase A: the former binary, as nothing else changed. From `record-executions` on: the former binary too, because it works on the new schema, as long as no Capacity is in a module, format or placement that it does not know: release these first. A backup from before would not know what lives on `main`. What the former server concludes has no execution of its own in the record: while both run, and after a way back, `a2p capacity show` can name an earlier execution of such a request, or one without an end. Nothing repairs this afterwards; the pipeline of the history is right. An offering: remove the line. What was made by it goes on, nothing new is made. A placement or a module cannot be removed while Capacities use it.

## Proof

| Layer | What it proves | Where it runs |
|---|---|---|
| Unit | Domain without an engine; choice of a placement; startup checks | Every change |
| Golden files | The bytes on `main` are those of before | Every change |
| Conformance | *One* test, for every module: same order, same bytes; `Parse(Render(x)) = x`; refuses what it did not write; a silent engine gives `execution_unknown` or `unknown`, never an error of another; no output that looks like a secret; nothing written | Every change, also for a module added later |
| Imports | The rules of the [dependency diagram](target.md#which-package-may-import-which) | Every change |
| Scenarios | Real GitLab, PostgreSQL, Argo CD, Crossplane, Terraform, in kind | Before each phase ends: `scripts/e2e.sh all` |
| Cloud | Real accounts: create, observe, change, drift, release, refusal, interruption, revocation | `scripts/e2e.sh aws` and `gcp`, by hand, with a sandbox |
| Across engines | The same requests, once for each engine: same answers, same phases, and a table of what differs | In the cloud scenarios |

**A mock proves no cloud.** An emulator may help to write a chart; it closes no bead. A scenario that could not run is written down as not run.

**Security**, each with a test that tries the forbidden thing: a job of placement 1 takes the role of placement 2; a job that only looks takes the role that applies; an agent asks for a placement that is not in its policy; a branch adds an `external` data source; a job of a fork asks for a token of the project; a merged file takes the name of an Application of the platform, or gives a chart another image; a request, or a file that was merged without a2p, names another agent's bucket or namespace; a
role without the boundary is created; a workload of another namespace, or another cluster, uses a grant; a grant is used 15 minutes after its release; a secret is searched for in Git, the database, logs, states, artifacts and answers.

## Risks and assumptions

**Must be confirmed by a person.** No answer blocks phases A and B.

| Assumption | Who can say | If it is wrong |
|---|---|---|
| A sandbox account on AWS and a project on GCP, with someone who can create roles and federation once | Cloud team | C to E cannot be proven. The code exists behind configuration that nobody enables, and is called unproven |
| The production GitLab: gitlab.com or self-managed, its version, whether its issuer can be read by AWS | Platform team | Self-managed and private: publish the keys in a bucket, or upload them (GCP) |
| Clusters are EKS and GKE, and their issuers may be trusted by the accounts of placements | Platform and security teams | Pod Identity on EKS |
| Data residency "European Union", 30 days of former versions, 7 days of backups | Data owners, legal | Settings of an offering |
| Private network paths from clusters to databases exist | Network team | `managed-*` offered only where they do |
| A person approves each request | Owner | A rule in GitLab, not in a2p |
| Which team owns charts and root modules | Platform team | |
| Tags for cost attribution | FinOps | Names of tags are configuration |

**Must be tried first, technically.** Each is a task at the start of the change that needs it.

| Uncertain | Why it matters | Fallback |
|---|---|---|
| That GitLab's token carries the audience that the definition of the job states, and that a trust policy can test it beside `sub` | Placements that share a GitLab are apart | One project of requests per placement |
| How a live AWS session behaves when its role is deleted | The order of a revocation | Deny first, then delete: documented |
| A provider's ProviderConfig with a ServiceAccount of its namespace, published for AWS on 2026-12-24 | One identity per placement in one cluster | One role that assumes the others |
| Memory of the AWS and GCP providers on a 16 GB machine | The proof here | Only the packages for storage and IAM; replace the default activation |
| That Argo CD's deletion waits for a managed resource whose bucket is not empty, and says why | `released` must not be early | The module reads the managed resource itself |
| Which data source of each provider lists a resource by name, with its account and tag | Taking over what a killed job left, and the proof of an end | The provider's own command in the image |
| Whether a fine-grained token of GitLab can rotate itself | Renewal without an identity that makes tokens for others | An administrator's job |
| Whether RDS says in time that its backups reach past a moment | The last rows before a release | A final snapshot, which somebody has to remove |

**Risks of the design**

| Risk | Answer |
|---|---|
| The contract fits three engines that all start from a file on `main` | It is meant to. An engine that cannot would be a second way to write, and an ADR |
| One Crossplane for several placements concentrates roles | One cluster per environment; Terraform where that is not enough |
| Terraform's evidence is minutes old | Said in `observed_at`; a shorter schedule costs runner time. A Capacity that must be seen live belongs to Crossplane |
| Configuration of offerings is read at startup | Several servers may differ during a rollout. A server that does not know the module of a request leaves it to another, as for an unknown kind today |
| Two engines for one kind doubles what must be maintained | Only object storage gets both, as a proof. The next kinds get one |
| The jobs of attachments to managed databases can read the secrets of all of a2p's databases in a placement | Source, values and image of the chart are pinned in the cluster; one placement per trust domain |
| Persons have to merge everything | By design. If the volume makes them click without reading, the rule is to be reconsidered, in GitLab |
