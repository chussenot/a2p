---
title: The capacity control plane
description: Which part of a2p knows what, who decides, how a request becomes a running resource, what each layer may do, and what still holds when one of them is lost.
audience: everyone
---

# The capacity control plane

Agents ask, a person decides, and existing tools provision. a2p is the part between them: it checks who
asks, turns the request into a merge request, and records what became of it. It has no way to create a resource.

```mermaid
flowchart LR
    A[agent] -- "request, by token" --> S[a2p serve]
    B[reader] -- "reads, by token" --> S
    S -- "records first" --> D[(PostgreSQL)]
    S -- "one branch, one merge request" --> G[GitLab]
    O[owner] -- "merges or closes" --> G
    G -- "main, every 30 s" --> C[Argo CD]
    G -- "pipeline of main" --> T[Terraform]
    C --> R[caches, services, attachments]
    C --> X[Crossplane] --> L[GitLab groups]
    T --> N[namespaces]
    S -. "reads only" .-> G
    S -. "reads only" .-> K[Kubernetes]
    M[administrator] -- "a2p agent, a2p capacity" --> D
```

## Five things that are easily confused

| | Question | Where it is true | In an answer of a2p |
|---|---|---|---|
| Desired state | What should exist? | The files on GitLab's `main` | `parameters` |
| Accepted change | Did the owner agree to this request? | The merge request | `change`, condition `Accepted` |
| Provisioning operation | Did a tool execute it? | The Terraform pipeline, or Argo CD's synchronisation | condition `Applied` |
| Observed provider state | What does the tool say of each resource? | Kubernetes, Crossplane, Argo CD | `resources`, before version `2027-01-01`. Since then only the reason and the message of `Available` |
| Availability | Can the agent use it now? | The resources themselves, read together | condition `Available`, phase `ready` |

None follows from the one before. A merged request may wait for a runner. A pipeline that passed may be followed by a deletion by hand.
A synchronised Application may have a pod that cannot start. So a2p says `ready` only after it has read every resource, compared it with `main` and found
it working, and gives the time at which it looked.

## Who is the authority

| Fact | Authority | If it disagrees with the database |
|---|---|---|
| What should exist | GitLab's `main` | `main` wins, and the difference is recorded |
| Whether a request was accepted | GitLab | GitLab wins |
| What exists | Kubernetes, and GitLab for its groups | What exists wins, at the next observation |
| Who an agent is, what it may ask for | PostgreSQL | |
| Who owns a Capacity, which key was used | PostgreSQL, with a copy in GitLab | Nobody can see, change or release the Capacity until the owner has corrected `main` |
| What happened, and when | PostgreSQL | |

The database is therefore not a second description of the platform. Nothing is provisioned from it, and losing it stops requests, not resources.

## From a request to `ready`

1. The server checks the token, the profile, the policy and the parameters, and that the name is free.
2. It records the Capacity, the request and its key in one transaction. From here on the request cannot be lost or doubled, whoever stops.
3. It creates one branch with one commit in the agent's name, and one merge request. If GitLab or the server fails, any server goes on later.
4. The owner reads the change, for a namespace also Terraform's plan, and merges or closes.
5. Argo CD or the pipeline of `main` applies the file. a2p has no part in it.
6. The server notices the decision, looks at the execution and at the resources, and records which execution it was and each difference until the phase is `ready`. Then it looks once a minute.

A change and a release take the same way. An administrator has no other one either.

[Three ways to provide capacity](providing-resources.md) says why each resource has one tool, and one only.

## Who may do what

| Who | Holds | Can | Cannot |
|---|---|---|---|
| Agent | A token of a2p, of which the database has the digest only | Ask for the kinds and plans in its policy, within its limits; see and release its own | See another agent's, or learn that they exist; choose or see a placement; reach GitLab |
| Reader, such as Backstage | A token of a2p for the [catalog](../reference/catalog.md) only, of which the database has the digest | See the Capacities of every agent | Request, change or release one; see a policy, a request or the history; read a Secret |
| Server | A GitLab account for one project; a database role; in each cluster, a Kubernetes identity that only reads | Create branches and merge requests; record | Merge, approve, close, write to `main`; change an agent, a policy or an event; read a Secret; write to a cluster |
| Administrator of a2p | A database login of their own | Make, limit, suspend and revoke agents; make and revoke readers; read everything; ask for the release of any Capacity | Get around the merge request; change or remove an event, unless they first remove the trigger that refuses it |
| Owner | The GitLab project | Accept or refuse; correct `main` | |
| Argo CD, Terraform's runner | A token that reads; the runner's own rights | Apply `main` | Write to Git |

The limits are set in GitLab, PostgreSQL and Kubernetes, not only in the code: a fault in the server does not give it more rights.
What a thief of each token could do is in [Run the server](../how-to/run-the-server.md#if-a-token-of-the-server-is-stolen).

An agent is recognised by an id that never changes. Its name, its token and its policy can change without a Capacity changing hands, and the name of a
revoked agent is not given to another one's history.

## What a merged file can do

The owner reads what is merged, and can miss a line. For Argo CD one line is enough: an Application says what is installed, from where, and with which rights. It could follow a
branch that somebody changes later, without another merge, or give a chart another image. So the cluster itself refuses what a2p would not have written, whoever wrote it:

- **The admission policy `a2p-application`** looks at every new Application and at every change of what one says. The platform's own pass: those that its root Application delivered, which
  Argo CD notes itself, not those that have a name of the platform. Any other one must come from a listed directory of requests. Its project, repository, revision and chart must
  be together in the list for that directory. It has only the values that a2p gives this chart, each a whole number or one word, and the name that belongs to them. It installs into this
  cluster, and has no member that a2p does not write. One that is there keeps its `uid`: the file of another Capacity needs a release first. Nor can it take over the Application of another directory. When the list is missing, everything is refused.
- **The project `a2p-requests`** holds these directories, and lets them have Applications only. In Argo CD's project `default`, where they were before, a merged file could hold a
  right for the whole cluster, which a policy on Applications does not see. The project `a2p-groups` does the same for the directory of the groups.
- **A project for each declared placement**, such as `a2p-local-b`, limits what its Applications install: the kinds of object that the charts have, in the namespaces that they make
  and those of agents. The Applications of `local` are still in `default`: there the charts alone decide that.

The lists are in [`platform/a2p/applications.yaml`](../../platform/a2p/applications.yaml), not in the configuration of a2p. So a configuration that names another repository installs
nothing. A list that gets shorter stops nothing that runs, but from then on Argo CD cannot apply a change of it. Without the ConfigMap, the cluster refuses every change of an Application,
the platform's own included, so Argo CD cannot put it back: apply the file by hand.

This does not cover everything:

- The file of a `gitlab-group` or of a `namespace` is not an Application. A file of a group can hold a group with any values, and only review sees them. A file of a namespace is checked by
  Terraform's code, or by [the program that runs Terraform](../reference/a2p-terraform.md) when it has a state of its own, and its plan shows what it does.
- What the jobs of Terraform do is not in the merge request. It comes from the protected branch `pipelines` and from their image, so whoever is a Maintainer
  of `root/a2p`, or controls GitLab, controls what is applied ([ADR-0020](decisions/0020-terraform-per-capacity.md)).
- A merged change of `platform/` can change the policy itself. A request of a2p has one file, in a directory of requests: look at the list of files first.

## Two planes

The *control plane* decides and records: who asks, what a kind is, whether the policy allows it, how a request reaches `main`, and which phase a set of
facts amounts to. The *run plane* executes. It is Terraform in GitLab's pipelines, Crossplane and Argo CD, and none of it runs in a2p.

Between them is one *module* for each engine, a package of a2p that knows the engine's format. For a Capacity it gives the path and the content of
one file, how an agent connects, and later the evidence: what the engine did with the file, and the state of each resource. It decides nothing and writes nothing, and the
control plane makes the phase from the evidence by the same rules for every engine.

| Module | Kinds | Executed by | Read from |
|---|---|---|---|
| `terraform` | `namespace` | The pipeline of `main` | GitLab, with what the job published of the Capacity, and Kubernetes |
| `terraform-aws` | `object-storage`, `access`: unproven | The pipeline of `main` | What the jobs published, which is as old as the last of them. Kubernetes for the namespace of an `access` |
| `terraform-gcp` | `object-storage`, `access`: unproven | The pipeline of `main` | As `terraform-aws` |
| `crossplane-aws` | `object-storage`, `access`: unproven | Argo CD, then Crossplane | Kubernetes, where Crossplane says what it last read in AWS, and GitLab for the history of `main` |
| `crossplane-gcp` | `object-storage`, `access`: unproven | Argo CD, then Crossplane | As `crossplane-aws` |
| `crossplane` | `gitlab-group` | Argo CD, then Crossplane | Kubernetes, and GitLab for the history of `main` |
| `argocd` | `cache`, `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka`, `attachment` | Argo CD | Kubernetes, and GitLab for the history of `main` |

An *offering* binds a plan of a kind to a module and to *placements*, the places where it can be made. a2p has its own for the placement `local`; the operator declares others in the
[configuration](../reference/cli.md#offerings), and the policy of an agent opens them. The control plane takes the first placement that the policy lists. It weighs nothing, and takes no other one
when that is down, for this would be a decision about data. The agent chooses the plan and never sees the placement. A placement can be in
another cluster than a2p: the tools of that cluster make what is requested there, and a2p reads it. What is used together is in one cluster
([ADR-0019](decisions/0019-offerings-and-placements.md), [ADR-0025](decisions/0025-several-clusters.md)).

The contract is the interface `Module` in `internal/runplane` ([what it says of a connection](run-plane/target.md#a-connection)). A kind is added in
`internal/capacity` and in the module that executes it. A new engine
is a new package, one line in `cmd/a2p/modules.go`, and a call of `runplanetest.Run`, the test that every module passes. The program does not start with
a kind that has no module or two.

**Neither needs a version of the capability any more.** Version `2027-01-01` names no engine, and a kind that is added belongs to it
([ADR-0023](decisions/0023-engine-neutral-capability.md)). The former versions are served as they are, and allow only these three names as `provisioner`. So an engine with another name
can make only kinds that those versions do not have.

**Module, format and placement are recorded with each Capacity**, when its request is accepted, and every later step uses what was recorded, not what the configuration says by then. A *format* is a number for the
content of a module's file: other bytes for the same Capacity are a new format. A module reads every format it ever wrote, and no file is rewritten because a newer
format exists. The modules `argocd` and `terraform` have two: format 1 for what a2p offers itself, and format 2 for what the operator offers, from which the settings can be read back.
`crossplane` has the first only, and `terraform-aws`, `terraform-gcp`, `crossplane-aws` and `crossplane-gcp` the second only. A server does not start without the module, the format and the placement of every living Capacity, because it could neither
observe, change nor release it. One that runs already, beside a newer server, would look for a file where it is not and take the Capacity for released: so it leaves alone what it cannot read.

**An execution is what an engine did for a commit of `main`**: a pipeline, or an operation of Argo CD. It counts for a request when its commit contains that of the
request. So an engine knows nothing of requests, one execution can count for several, and a request can have several, one after the other. The one that counts is
recorded with the request until that has succeeded, and stays then: every later commit is executed too, and contains the request's. a2p starts, cancels and
repeats none. The owner does, in the engine. An administrator [reads all of this](../how-to/read-the-history.md). An agent reads in its history that something was executed, and when. Only the versions before
`2027-01-01` tell it the name of the engine, and the pipeline if there was one.

The reasons are in [ADR-0018](decisions/0018-execution-modules.md), and what comes next in the
[study](run-plane/index.md).

## What still holds when something is lost

| Lost | Resources | Requests | Then |
|---|---|---|---|
| A server | Run on | Another server goes on, or the same one at its next start | Nothing to do |
| GitLab, for a time | Run on. Argo CD changes nothing | Refused; those recorded wait | They go on by themselves |
| GitLab, for good | Run on | As above | Restore it, or make it again from its `main` |
| The database, for a time | Run on | Refused with 503 | Nothing to do |
| The database, for good | Run on | Refused | Restore a backup; `a2p registry import` takes the rest from GitLab |
| The answer of a cluster | Run on | A creation there is refused with 503, since nobody can say whether its name is free. The others are accepted; the phase is `unknown`. Other clusters are as before | Nothing to do |
| A cluster | What is in it is lost | As above | Make it again: Argo CD and the pipeline apply `main` |

The commands: [Recover from a loss](../how-to/recover.md).

## What it does not do

- **It approves nothing.** Rules for merging small changes without a person would belong to GitLab.
- **It repairs nothing.** Argo CD and Crossplane do so continuously, Terraform at the next apply. a2p says `drifted`.
- **It does not guess.** If a system does not answer, the phase is `unknown`, and if two records of an owner disagree, nobody owns the Capacity.

The reasons: [ADR-0007](decisions/0007-git-only-writes.md) (two writes), [ADR-0009](decisions/0009-gitlab-gitops-source.md) (GitLab as the source),
[ADR-0010](decisions/0010-postgresql.md) (the database), [ADR-0011](decisions/0011-agent-identity.md) (identity),
[ADR-0012](decisions/0012-request-and-audit-data.md) (records), [ADR-0013](decisions/0013-consistency-and-observation.md) (consistency) and
[ADR-0017](decisions/0017-read-only-catalog-access.md) (readers).
