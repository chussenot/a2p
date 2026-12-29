---
title: Engines and clouds
description: How Terraform, Crossplane and Argo CD each execute a Capacity in AWS and GCP, which engine for what, which identities exist, and what a theft of each of them gives.
audience: contributors, maintainers
---

# Engines and clouds

Facts were checked on 2026-12-28 in official documentation, or in the source at the released tag. *Inferred* marks a conclusion of this study. **Nothing here ran against a real account**: what must be tried
before it is relied on is listed in [Risks](migration.md#risks-and-assumptions).

## Terraform

### What the documentation settles

| Question | Fact |
|---|---|
| Terraform or OpenTofu | Terraform 1.17.3 is under the Business Source Licence, which [allows internal production use](https://github.com/hashicorp/terraform/blob/main/LICENSE). OpenTofu 1.13 adds [encryption of the state](https://opentofu.org/docs/language/state/encryption/) and uses the same providers |
| Lock | S3 has [native locking](https://developer.hashicorp.com/terraform/language/backend/s3), off by default (`use_lockfile`); DynamoDB is deprecated for it. GCS [locks by itself](https://developer.hashicorp.com/terraform/language/backend/gcs) |
| Size of a state | Google advises [at most 100 resources, ideally a few dozen](https://docs.cloud.google.com/docs/terraform/best-practices/root-modules). A bucket with encryption, versioning, lifecycle and policy is six |
| Secrets | [`sensitive` values are in the state](https://developer.hashicorp.com/terraform/language/state/sensitive-data), in the plan file and in JSON output. [Ephemeral values and write-only arguments](https://developer.hashicorp.com/terraform/language/manage-sensitive-data/ephemeral) are not |
| One resource fails | The others go on; nothing is rolled back |
| `prevent_destroy` | [Does not protect once the block is removed](https://developer.hashicorp.com/terraform/language/block/resource), which is what removing a file does |
| `terraform plan` | Runs code: an `external` data source or a provider of the branch [executes with the plan's credentials](https://www.runatlantis.io/docs/security.html) |
| The pipeline's file | Can be [in another project or on another branch](https://docs.gitlab.com/ci/pipelines/settings/), in every edition of GitLab. Then a branch cannot change the jobs |
| GitLab's token for AWS | From a self-managed GitLab, a trust policy can test [`sub` and `aud` only](https://docs.gitlab.com/ci/cloud_services/aws/); more claims can be put into `sub`. GCP can test [any claim](https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-deployment-pipelines) |
| Order | `resource_group` [serialises, it does not order](https://docs.gitlab.com/ci/resource_groups/) |

### The execution contract

GitLab CI stays. It has the reviewed plan, the protected branch, two runners with two identities, logs and retries, and it is where the owner already looks. What changes is the unit
([ADR-0020](../decisions/0020-terraform-per-capacity.md)):

```mermaid
sequenceDiagram
    participant S as a2p serve
    participant G as GitLab
    participant P as Plan job
    participant A as Apply job
    participant C as AWS or GCP
    S->>G: branch and merge request: one JSON file
    G->>P: image with modules, providers and script
    P->>C: read-only role: refresh, plan
    P-->>G: plan in the merge request
    Note over G: the owner merges
    G->>A: image, protected runner
    A->>A: read the file of the newest main, lock this Capacity's state
    A->>C: apply role of the placement: apply
    A->>C: plan again: what does the cloud say now?
    A-->>G: evidence/UID.json, without secret
    S->>G: read evidence/UID.json
```

- **One state per Capacity**, under its `uid`, which is never used again, in a bucket of the placement's own account or project. One agent's failure, lock or slow database is nobody else's.
- **Data in, nothing else.** The repository of the desired state holds JSON files. The root modules, the providers and the script are in the runner's image, whose digest is pinned; the pipeline's file is on a protected branch that a2p's token
  cannot write. A branch can therefore change values, which are checked against a schema, and no code. What [ADR-0007](../decisions/0007-git-only-writes.md) left open is then closed for requests of agents. `terraform/platform` is still code of the repository, planned with a role that only reads the cluster of today.
- **An apply converges on the newest `main`**, not on its own commit. So order does not matter, a retry is always right, and an old pipeline cannot undo a newer one. Two for one Capacity wait for its lock.
- **A removed file is a destroy** of that one state, and only when a commit of `main` removed it. Loss is prevented in the provider, where a removal of the block does not remove it: no `force_destroy`, protection against deletion for databases, backups that stay. A scheduled job tries a refused release again.
- **A saved plan is applied**, never a new one, and only if `main` still has the file it was made from. Terraform refuses a plan whose state changed since.
- **Each job has one audience**, `a2p:<placement>:plan` or `a2p:<placement>:apply`, which the trust of the placement's role names. It is set where a branch cannot write.
- **Evidence is a second plan.** After an apply, and on a schedule, a read-only plan compares the cloud with the file: *no action* is matching, *update* is different, *create* is absent. A program in the image writes that
  to `evidence/<uid>.json`, by a schema of a2p. The plan file itself, which holds values in clear, is never kept.
- **An interrupted apply** leaves a lock and at most some resources that the state lacks. The next one releases a lock that no job can hold any more, asks the provider by name, and takes over what has the `uid` of the Capacity. So neither needs a person who types a name into a job.
- **What holds data is made once.** While the file is there, an apply refuses to delete, to replace or to make again a bucket, a database or a namespace. What was lost is released and requested anew, so that nobody takes an empty one for the former.
- **An end is proven at the provider**, not by an empty state, and written into the state.
- **Every merge is executed.** GitLab cancels waiting pipelines when a newer commit comes, by default; that is off.

A dedicated service such as Atlantis, or a runner of our own, would be another way to run the same image and write the same document. Nothing in a2p would change but where the module reads it.

## Crossplane

### What the documentation settles

| Question | Fact |
|---|---|
| Version | [2.5.0](https://github.com/crossplane/crossplane/releases). Claims are legacy: [namespaced composite and managed resources](https://docs.crossplane.io/latest/whats-new/) replace them |
| Connection details of a composite | [Removed](https://docs.crossplane.io/latest/guides/connection-details-composition/); a managed resource still writes its own Secret |
| `Synced` and `Ready` | About the last reconciliation. `observedGeneration` says of which specification, unless the provider wrote the condition after an operation in the background, and [Argo CD's built-in health check does not look at it](https://raw.githubusercontent.com/argoproj/argo-cd/v3.6.7/resource_customizations/_.crossplane.io/_/health.lua) |
| A composite that is deleted | By default it **vanishes before its cloud resources do**; [waiting for them](https://docs.crossplane.io/latest/composition/composite-resources/) is an alpha feature, which Argo CD's foreground deletion disables |
| A managed resource that is deleted | Keeps its finalizer [until the external resource is gone](https://docs.crossplane.io/latest/managed-resources/managed-resources/) |
| Providers | [AWS 2.11](https://github.com/crossplane-contrib/provider-upjet-aws/releases) and [GCP 3.2](https://github.com/crossplane-contrib/provider-upjet-gcp/releases), Apache-2.0, pulled without an account; one package per service |
| CRDs | About [3 MiB of API server each](https://docs.crossplane.io/latest/managed-resources/managed-resource-definitions/), all active until the default activation policy is replaced |
| Identity | On AWS, since 2.11, a namespaced ProviderConfig can use [a ServiceAccount of its own namespace](https://raw.githubusercontent.com/crossplane-contrib/provider-upjet-aws/main/AUTHENTICATION.md). On GCP it impersonates, from the provider's one identity |
| Upgrades | AWS minor versions carry breaking changes of fields; GCP 3.0 needed a migration of stored versions |
| Experience | A garbage collection [deleted 230 database objects](https://www.vshn.ch/en/blog/how-we-used-crossplane-for-the-things-we-should-not-have/) of a platform with 1,300 databases, during maintenance |

### The execution contract

**A Capacity is one Argo CD `Application` of a chart that holds managed resources**, as every service already is ([ADR-0021](../decisions/0021-crossplane-by-chart.md)). There is no Composition and no composite resource of ours.

- The deletion is honest: Argo CD removes the managed resources and waits for their finalizers, so the Application is gone when the cloud resources are; a job then writes down that it was so, which a cluster that was built anew does not have. With a composite, `released` could be said too early.
- Delivery, observation, release and repair are what the Argo CD module does already, tried on this platform. New is a health check that compares what the provider read in the cloud with the file, else a change is `ready` for the moments before Crossplane has seen it.
- What a chart cannot do is use a value that only exists once another resource does. Crossplane's references between managed resources cover roles, policies and buckets. The first Capacity they do not cover is the reason to
  write a Composition, inside the chart, unknown to a2p.
- **One namespace per placement**, with one namespaced `ProviderConfig` that only the platform writes. No `ClusterProviderConfig/default`. An `AppProject` per placement allows a request to install the listed kinds into that namespace only.
- **Management policies** omit `LateInitialize` where Git states a value. A paused object, or one whose provider is missing, cannot be deleted: that shows as `releasing`, and is a procedure.
- A provider has a fixed version, and a merged change upgrades it, first in the cluster of a non-production placement. `revisionActivationPolicy: Manual` is no safeguard: the former revision stops at once, and the new one waits.

## Argo CD

Two roles, told apart in the code by two modules:

| Role | For | Who corrects | Who owns the external resource |
|---|---|---|---|
| Engine | What runs in a cluster: `cache`, the services, their attachments | Argo CD | Argo CD, the Kubernetes object itself |
| Delivery | Managed resources of Crossplane | Argo CD the specification, Crossplane the cloud | Crossplane |

There is no competing owner, because the line is the object: Argo CD owns `spec` as far as Git states it, Crossplane owns `status` and what is outside. Fields that Crossplane adds are not in Git, so Argo CD's comparison does not
see them. The conditions keep their three sources: accepted by GitLab, applied by Argo CD, available as Crossplane says.

It is not the way to Terraform: a pipeline is, because a plan has to be read before the merge.

## AWS and GCP

A provider module is a recipe per kind and engine: which settings it takes, which name the resource gets, what an agent connects to. The rest is a chart or a root module.

| | AWS | GCP |
|---|---|---|
| Placement | An account and a region | A project and a region |
| Execution identity of Terraform | A role per placement; the trust policy names GitLab's issuer, the project whose job runs (`job_project_id`, not `project_id`), protected `main` and the audience of the job | A pool for GitLab, a condition on the project, a service account per placement for the exact audience and protected ref |
| Execution identity of Crossplane | A role that trusts the ServiceAccount of the placement's namespace | A service account that the provider's identity may impersonate |
| Limit on what it may create | [Permissions boundary](https://docs.aws.amazon.com/IAM/latest/UserGuide/access_policies_boundaries.html) required on every role it makes; organisation policies above | [Condition on the roles it may grant](https://docs.cloud.google.com/iam/docs/setting-limits-on-granting-roles); organisation policies above. Pub/Sub does not support that condition |
| Name of a bucket | `a2p-os-<name>-<part of the uid>`: a name that is never used twice. It can be read in the merge request, so an engine compares account and `uid` before it uses a bucket that exists | The same |
| Identity of a workload | A role that trusts the cluster's issuer and one ServiceAccount | The principal of one ServiceAccount, [granted directly](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity) |

**Differences that must stay visible**: the client library (a stock S3 client on Cloud Storage needs [a key that lives long](https://docs.cloud.google.com/storage/docs/authentication/hmackeys)), the days for which a deleted object is kept, multi-region
locations, how fast a revocation works. They are in the description of a plan and in the connection.

## Terraform or Crossplane

The same offering can be made by either. These are the reasons to choose, per type of Capacity:

| Criterion | Terraform by pipeline | Crossplane |
|---|---|---|
| Time until `ready` | A pipeline: a minute and more, plus the resource | Seconds, plus the resource |
| Reconciliation | At a merge | Continuous |
| Drift | Reported at the next scheduled plan, not corrected | Corrected within minutes, for the fields that are stated |
| Effect before the merge | A plan, resource by resource | None. The reviewer reads values |
| A change that would replace the resource | Terraform would do it; a2p's program refuses it | [Never done](https://docs.crossplane.io/latest/managed-resources/managed-resources/): it stays an error |
| The resource was deleted by hand | Reported; not made again under this Capacity | Made again, empty, and reported |
| `main` lost a file without a commit | Nothing | Argo CD deletes |
| State | A file per Capacity, to protect and to version | None apart from the cluster, which holds the relation to every resource |
| Worst accident | One Capacity | Everything in the cluster, if objects are deleted wrongly |
| Credentials | Exist for the time of a job | Always present in the cluster |
| Several accounts or projects | A role per placement; the job takes one | One provider process for all placements of a cluster; isolation by role, and by cluster |
| Evidence | As old as the last plan | Live |
| Provider maturity | HashiCorp's and Google's own | Generated from them; the same coverage, more frequent breaking changes |
| Upgrades | An image, tried on a plan | Provider and CRDs of a whole cluster at once |
| Day two | Known to most teams | Needs people who read Kubernetes conditions |
| Cost | Runner minutes | A provider per service, always running; CRDs in the API server |
| Cost visibility | Same for both: tags or labels with owner, Capacity and placement | |

| Scenario | Recommended | Because | The other one |
|---|---|---|---|
| Object storage, AWS | **Crossplane** | Many, cheap, quick; public access opened by hand must be closed again without a person | Terraform, where a plan must be read or no cluster should hold a role. Built too: it is the proof that the contract is independent of the engine |
| Object storage, GCP | **Crossplane** | As above | Terraform |
| PostgreSQL, RDS | **Terraform** | Few, minutes to make, losing one is the worst case; the plan shows a replacement; no permanent credential that can delete databases | Crossplane never replaces, which is safer in that one respect |
| PostgreSQL, Cloud SQL | **Terraform** | As above | |
| Queues and topics | **Crossplane** | As object storage | Terraform |
| Access of a workload | **The engine of the service it names** | One owner, one place where a revocation is seen; continuous correction of a widened policy where Crossplane does it | |
| What runs in a cluster | **Argo CD** | No external resource | |

Neither owns everything, and that is not a compromise. Which one a kind gets is a line of the operator's configuration, and an agent cannot tell.

## Identities and trust

```mermaid
flowchart LR
    subgraph T1["Agent's side"]
        agent[1 Agent]
        wl[6 Workload<br>a ServiceAccount]
    end
    subgraph T2["Control plane"]
        s[3 a2p serve]
        own[2 Owner of a Capacity<br>a row, not a login]
    end
    subgraph T3["Delivery"]
        o[Person who merges]
        g[GitLab main]
    end
    subgraph T4["Execution, one per trust domain"]
        w[4 Runner, Crossplane, Argo CD]
    end
    subgraph T5["Cloud, one account or project per placement"]
        r[5 Role of the placement]
        res[Resource]
    end
    agent -- token --> s
    s -. records .-> own
    s -- "may propose" --> g
    o -- "decides" --> g
    g --> w
    w -- "short-lived, by federation" --> r --> res
    wl -- "short-lived, by federation" --> res
```

| Identity | Proves itself by | May | May never | If it is stolen |
|---|---|---|---|---|
| 1 Agent | A token of a2p | Ask for its kinds, plans and placements; see its own | Name an account, reach GitLab or a cloud | Requests in its name, which a person still has to merge |
| 2 Owner | Not a login: the agent's id in the registry | Own | | |
| 3 a2p | GitLab account with two writes; for each cluster, a Kubernetes token with `get`; a database role | Propose; read objects and evidence | Merge; read a Secret or a state; **hold any role of AWS or GCP** | False merge requests, for a person to refuse; the names of everything |
| 4 Execution | A runner's id token for `main`; a ServiceAccount of a placement | Take the role of its placement | Accept a change; as a job, get another placement's role by a change in the repository of requests | The machine that runs the jobs: every placement whose jobs it runs, for as long as it is held |
| 5 Role of a placement | Federation | Make the listed kinds of resource, under a boundary | Create a role without the boundary, or a user, or a key, or a policy on a bucket | The data of this placement: it writes the trust of the roles it makes, which least privilege cannot limit. An organisation's policy can |
| 6 Workload | Its ServiceAccount's token | Use the one resource that was granted | Administer it | That resource, until revoked |

**A compromised control plane reaches no account.** This follows from what it holds, not from care in its code. GitLab is another matter: who controls it, or is a Maintainer of the project of requests, controls every placement that trusts it. That is the price of delivery by Git, and it is why production can have a GitLab and an a2p of its own. Two things would break it, and are refused by design: a cloud role for observation, and a merge without a person or a rule
that belongs to GitLab.

**Trust domains.** The unit of isolation is the placement: an account or project with its own role, state bucket, namespace and ProviderConfig. Runners and clusters are shared inside one environment and **not** between
production and the rest, because one provider process can take the role of each of its placements. One a2p can read several clusters ([ADR-0025](../decisions/0025-several-clusters.md)). A cluster per tenant is possible with the same model and is not built: nothing asks for it.

**Never in a2p**: keys of a cloud, of any lifetime. Never anywhere: an access key or a service account key. Federation gives sessions of an hour or less.

**What revocation means.** Taking a permission away acts on live sessions, but not at once: AWS says ["a few minutes"](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_credentials_temp_control-access_disable-perms.html), Google [2 minutes typically, 7 or more
at times](https://docs.cloud.google.com/iam/docs/access-change-propagation). So the grant is removed first, its identity last, and `released` promises that the grant is gone, not that the last session ended.

**Audit.** The id and the owner of the Capacity are in the tags of the resource, the pipeline is in the session name of the role, and `a2p capacity show` knows the request, its merge and its execution. So CloudTrail and Cloud Audit Logs lead back to the agent and the merge request.

**Network.** The runner and the provider need egress to the cloud's API, the image registry and nothing else. Databases are private only. Keys for encryption are the provider's by default; a key of our own is a setting of an offering, and needs
the account's administrator.
