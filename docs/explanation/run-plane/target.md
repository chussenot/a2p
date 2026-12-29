---
title: Target architecture
description: The control plane, the run plane and the contract between them, the domain with offerings and placements, modules and their registry, who owns which fact, and the Go packages.
audience: contributors, maintainers
---

# Target architecture

## Two planes, and where the line runs

```mermaid
flowchart TB
    agent[Agent] -- "UCP, a token of a2p" --> proto
    bs[Backstage] -- "catalog, a reader's token" --> proto
    subgraph bin["a2p serve"]
        subgraph cp["Control plane"]
            proto[Protocol<br>UCP and HTTP]
            life[Requests, delivery,<br>follower, observer]
            dom[Domain<br>kinds, offerings, placements,<br>policy, phases]
            reg[Module registry]
        end
        subgraph mods["Modules: the run plane's side in the binary"]
            tf[Terraform]
            xp[Crossplane]
            ac[Argo CD]
        end
    end
    db[(PostgreSQL)]
    subgraph rp["Run plane: where things are executed"]
        git[GitLab<br>desired state and pipelines]
        runner[Runner<br>Terraform]
        argo[Argo CD]
        cross[Crossplane]
    end
    aws[AWS accounts]
    gcp[GCP projects]
    k8s[Kubernetes clusters]
    proto --> life --> dom
    life --> reg --> mods
    life --> db
    life -- "one branch, one merge request" --> git
    mods -. "read only" .-> git
    mods -. "read only" .-> argo
    git --> runner --> aws & gcp & k8s
    git --> argo --> k8s
    argo --> cross --> aws & gcp
```

The run plane is mostly **not** in a2p. Runners, Argo CD and Crossplane already execute, isolate, retry and keep state; a scheduler or worker of a2p would be a
poorer copy of them, with credentials to protect. What a2p has of the run plane is the modules: code that knows an engine's format and can read what it
says. A module holds no credential of a cloud and writes to nothing.

| | Decides | Knows | Must not know |
|---|---|---|---|
| Protocol | How a request and an answer look, in each version | The domain | Engines, clouds |
| Domain | What can be asked, by whom, where, and what a set of facts amounts to | Nothing else | HTTP, SQL, GitLab, engines |
| Requests and observation | That a request is recorded once, delivered once, followed and observed | Domain, store, GitLab as the way to `main`, the *contract* of a module | Which modules exist |
| Module | Which file makes a Capacity, and what its engine says of it | Its engine, the domain | Agents, policies, the database, UCP |
| Execution environment | How and when main is applied | Its cloud role | a2p |

GitLab appears twice, in two roles that must not be confused. It is the control plane's **way to deliver** what was requested, for every module. And its pipelines are the **execution
backend** of the Terraform module only.

## Which package may import which

```mermaid
flowchart TD
    cmd["cmd/a2p<br>puts everything together"] --> server & store & mterra & mcross & margo
    server[server] --> runplane & store & capacity & ucp & gitlab & kube
    store[store] --> capacity
    runplane["runplane<br>contract, registry"] --> capacity
    mterra[runplane/terraform] --> runplane & gitlab
    mcross[runplane/crossplane] --> runplane & margo
    margo[runplane/argocd] --> runplane & gitlab
    gitlab[gitlab] --> upstream
    kube[kube] --> upstream
    capacity[capacity]
    ucp[ucp]
```

Rules, held by a test that reads the imports, not by goodwill:

- `capacity` and `ucp` import nothing of a2p.
- `runplane` imports `capacity`, and `upstream` for its errors. A module never imports `server`, `store` or `ucp`.
- `server` and `store` never import a module. Only `cmd/a2p` names one.
- `crossplane` imports `argocd`, because Argo CD delivers Crossplane's objects: that is a fact of the platform, and says who depends on whom.

### Why not the layout with `controlplane/`, `modules/`, `adapters/`, `platform/`

It was a hypothesis to test against the real graph. `ucp` is used by five files of `server`, all of them handlers; delivery, follower and observer do not know it. So the separation of protocol and lifecycle exists, at the level of
files. Making it one of packages would move 3,400 lines and 12,968 of tests that use internals, for no second user: there is one protocol and one process. It becomes worth doing
when a second protocol or a separate observer process appears. `gitlab`, `kube`, `upstream` are adapters already, whatever their directory is called. The only boundary that is
missing is the one towards engines, so that is the only new package.

## The domain

```mermaid
classDiagram
    class Kind {name; since; parameters; how it connects; what is lost}
    class Offering {kind; plan; settings; module; placements}
    class Placement {name; provider; account; region; residency; environment}
    class Policy {kinds; limits; plans; placements}
    class Capacity {uid; kind; name; owner; phase}
    class Decision {module; format; placement}
    class Request {action; parameters; key; policy version; status}
    class Execution {run; revision; times}
    class Evidence {resources; message; time}
    Kind "1" <-- "1..*" Offering
    Offering "*" --> "1..*" Placement
    Policy --> Kind
    Policy --> Placement
    Capacity --> Offering
    Capacity "1" --> "1" Decision
    Capacity "1" --> "1..*" Request
    Request "1" --> "0..*" Execution
    Capacity --> Evidence
```

**Capacity type** is what the code calls a *kind*: `redis`, `postgresql`, `object-storage`. It is a contract in the published API: parameters, how it connects, what a release
destroys. It is compiled in, because it comes with a description that agents rely on, and tests. Since `2027-01-01` it needs [no version of its own](../decisions/0023-engine-neutral-capability.md). Two things are the same kind only if an agent can use either without knowing which it
got: same parameters, same way to connect, same client library. That is why there is no kind `messaging`, and why `object-storage` states its *interface*
([scenarios](scenarios.md#d-messaging)).

**Offering** is one plan of a kind: `postgresql.small`, `object-storage.standard`. The agent already writes it, `{"kind": "postgresql", "parameters": {"plan": "small"}}`, so nothing new
is needed in a request. What is new is where it comes from. A plan was a row in the code. Now an operator can declare others, each with its settings, its module and its placements.
A kind without plans, as `namespace`, has one offering. The settings are written into the file, `capacity/<module>/<placement>/<kind>/<name>.json`, so that a reviewer reads real numbers, as
[ADR-0014](../decisions/0014-services-and-attachments.md) decided.

**Request, instance and attachment** stay as they are: the row `request`, the row `capacity` with its `uid`, the kind `attachment`. A second way to connect, `access`, comes with the first
cloud resource: an attachment delivers a *credential*, an access grant lets an *identity* in, and has neither Secret nor rotation ([ADR-0022](../decisions/0022-cloud-identities.md)).

### Placement

Where a Capacity is made: a cloud account or project with a region, or a cluster. It is a first-class concept, because four decisions hang on it: which execution identity is used,
where Terraform's state is, where data lives, and which failure or theft can reach what.

- The **operator** declares placements. A placement has a name, a provider, a cluster, an account, a region, a residency and an environment. It has no credential and no role: those belong to the run plane.
- The **policy** of an agent lists the placements it may use. One that is not listed is refused, also when a plan is allowed. The cluster of a2p is the placement `local`, which every existing policy
  has. This is what keeps a new line of configuration from granting something.
- The **control plane** chooses: the first placement of the offering that the policy allows. No scoring, no fallback to another one when a cloud is down: that would be a decision about data
  residency taken by an outage.
- The **agent** never names one and never sees an account. It sees what is part of the contract: region and residency in the description of the plan and in the connection.
- It never changes. Moving data is not an update; another placement is another Capacity.

### The execution plan

What the study was asked to consider as a separate object is three existing things:

| Part of the plan | Where it is |
|---|---|
| Offering, placement, engine, provider, format | The *decision*, recorded with the Capacity in the transaction that accepts it, and visible in the path of the file |
| Execution inputs | The file on the branch, which the module renders from parameters, settings and decision, and nothing else |
| Required permissions, recovery | The same for every Capacity of a module: in the reference, with the rights in `platform/` |

Persisting the plan again would be a second truth about the desired state.

## Modules

### What is a module, and what is not

| Candidate | Verdict |
|---|---|
| Capacity type | Not a module. A contract, compiled in, in `internal/capacity` |
| Offering | Not a module. Configuration |
| Execution engine × provider | **The module**: `argocd`, `crossplane`, `terraform`, later `crossplane-aws`, `terraform-gcp` … One Go package per engine; a provider adds a recipe per kind to it, and its real content is outside Go: a chart or a Terraform root module |
| Placement and account | Not a module. Configuration |
| Attachment and credential delivery | Not a category: a kind like the others, in the placement of the service it names. An `access` is made by the module of that service, an `attachment` by `argocd`, because it writes into a namespace of the cluster |
| Observation | Not apart: only who wrote a format can say what became of it |

### The contract

```go
// Module executes the Capacities of some kinds, through one engine. It writes to nothing: what it
// renders is delivered by the control plane, and applied by its engine once it is on main.
type Module interface {
    Describe() Description
    // CheckOffering says, before the server listens, what the module cannot do with an offering.
    CheckOffering(Offering, []Placement) []error
    // File is where the desired state of a Capacity is, relative to the repository.
    File(Order) string
    // Render gives its content, from the order alone: the same order gives the same bytes.
    Render(Order) ([]byte, error)
    // Parse reads back the file of the Order that is given, and refuses what Render would not have written.
    Parse(at Order, content []byte) (Order, error)
    // Connection says how an agent uses it: references, never a credential, and from the order alone.
    Connection(Order) *Connection
    // Observe says what became of an accepted revision and what exists. It does not decide the phase.
    Observe(ctx context.Context, look Look) (Evidence, error)
}
```

| Operation asked for | Where it is, and why it is not a method |
|---|---|
| Discover | `Describe`: name, contract version, newest format, engine, providers, kinds |
| Validate | The domain checks parameters before a module is asked. `Render` refuses what the module cannot make, such as a setting that it does not know |
| Plan | The engine's, on the merge request, when it has one. The control plane reads the state of the change's pipeline already |
| Apply, change | `Render`, then the common delivery. An engine converges on `main`; there is nothing to call |
| Delete | The file is removed, by the common delivery |
| Observe | `Observe` |
| Recover | Convergence: every engine applies the newest `main` again. What only a person can do is a procedure, not a method |
| Cancel | Before the merge, the owner closes the request. Afterwards only another request undoes it. An execution that the owner cancels is observed as `execution_canceled` |

A module that ran outside the binary would exchange the same values, so a later gRPC module or worker is an implementation of this interface and changes nothing else.

**Identities.** An *operation* is the request: `req-…`, made by the control plane, in the branch, the commit and the merge request. An *execution* is what an engine did for a revision of `main`: the
id of a pipeline, or the operation of an Application. One request can have several executions, and the last one that contains its commit counts. The commit joins the two, so an execution
never needs to know the request.

### A connection

A `Connection` is an interface, such as `redis`, with either attributes or the reference to a Secret. A module gives none for a kind that is not used by others. There is one form for all kinds, so that
a later one, such as a bucket with its name and its region, needs no new contract and no version of the capability.

- **The table of kinds says what a kind has**: its interface and the names of its attributes, or of the keys of the Secret. The description of a service, which agents read, names both from this table.
- **The conformance test compares.** `runplanetest.Run` asks each module for a connection of each of its kinds, and fails when it has another interface, a name more or less, an empty
  value, or a value that is neither a string nor a whole number. A schema cannot find a name that is missing: it allows every one.
- **The server translates, not the module.** Version `2027-01-01` says the connection as it is. For `2026-12-25` and the catalog, the server makes one of their two closed forms from it, `host` and `port` or `secret`.
  One that fits neither is of a kind that those do not have.

This came with version 3 of the contract. In version 2 a module could return anything, and it was the answer of the API.
Since version 4, a module is given the reader of one cluster with each `Look`, that of the placement, and has no other ([ADR-0025](../decisions/0025-several-clusters.md)).

### Evidence

```mermaid
sequenceDiagram
    participant E as Engine
    participant M as Module
    participant O as Observer
    participant D as Domain
    participant P as PostgreSQL
    E->>E: reconcile or apply main
    O->>M: Observe(order, on main, accepted commit)
    M->>E: read
    M-->>O: Evidence: execution, resources, message, time
    O->>D: Decide(facts)
    D-->>O: phase, reason, three conditions
    O->>P: record, with the time of the evidence
```

- **Structured, never a log.** The status of an object, or a document whose schema a2p owns. A module that cannot tell answers `execution_unknown`.
- **A Capacity of several resources** has one state per resource; it is `ready` when every one matches and works. A bucket whose encryption is missing is `drifted`, though the bucket is there.
- **What a provider chose does not come back.** The published schemas promise a connection in every phase, made without reading anything. So names are chosen such that they are known before: a bucket by the Capacity's `uid`, a database by the domain of its placement. The engine compares them with what the provider reports, and fails if they differ.
- **Evidence has its own date.** A live object is read at the time of the observation. Terraform's document is as old as the last pipeline. A placement says how old the evidence may get; older evidence makes the phase `unknown`
  with `evidence_stale`. The rule of three minutes stays, and says something else: that the *observer* stopped.

```mermaid
stateDiagram-v2
    [*] --> requested
    requested --> rejected: closed
    requested --> provisioning: merged
    provisioning --> reconciling: applied, not working yet
    provisioning --> failed: execution failed
    failed --> provisioning: executed again
    reconciling --> ready: every resource matches and works
    reconciling --> degraded: provider reports an error
    ready --> degraded
    degraded --> ready
    ready --> drifted: differs, no execution under way
    drifted --> ready
    ready --> provisioning: a change was merged
    ready --> releasing: a release was merged
    releasing --> failed: removal refused
    failed --> releasing: tried again
    releasing --> released: removal executed, nothing left
    released --> [*]
    rejected --> [*]
```

The phases are today's. Any phase can become `unknown` and return, and a phase with changes on the way can be any of the first ones again. No engine needs another one: a finite engine stays in `provisioning` while it runs, a continuous one in `reconciling`.

### Registry

Built once at startup, by `cmd/a2p`, from modules that are compiled in and offerings and placements from the configuration. Before the server listens it checks, and otherwise exits with 1 and a line for each
fault:

1. every module has a name of its own and speaks this version of the contract;
2. every offering names a kind, a module that executes it, and placements of a provider for which that module has the kind;
3. every kind of the code has a module; a placement whose services are connected by an `attachment` or an `access` offers that kind too;
4. no two pairs of module and placement write to the same directory, and none to a directory inside another's;
5. every *living* Capacity of the database has its module and its placement. Removing a module or a placement that still has Capacities is an error at startup, not at the next observation. Removing an *offering* is not: what exists goes on, and nothing new is made.

Nothing is registered by `init()`, and nothing can be added afterwards.

### Compiled in, not loaded

| Way | Compatibility | Security | Operation | Verdict |
|---|---|---|---|---|
| Compiled in, named by `cmd/a2p` | The compiler | One binary to trust | One artifact | **Chosen** |
| Registered by `init()` of an import | The compiler | The same | Order and presence are invisible | No: it is what is being removed |
| Go's `plugin` | Same toolchain and same versions of every shared package, Linux and macOS only, cannot be unloaded | Code in the process | Breaks at each upgrade of Go | No |
| gRPC beside the server | A versioned protocol | Another process, with its own identity | Health, order of upgrades, retries | When someone who does not release a2p must ship a module. Nobody asks for it |
| Isolated workers | Same | Best isolation of credentials | Most | Exists: runners and controllers |
| Declarative: chart, Terraform root module | A file format | No code in the server | Released apart from a2p | **Used**, for everything that is the provider's |

The last line matters most. What changes often, how a bucket is made in an account, is a chart or a Terraform module, outside the binary. The Go of a module is its format and how to read its engine.

### Versions

Four versions, which move apart:

| Version | Of | Changes when |
|---|---|---|
| UCP and the capability | The agent's contract | An answer gets or loses a member ([ADR-0016](../decisions/0016-capability-versions.md)). Since `2027-01-01`, a new kind needs none ([ADR-0023](../decisions/0023-engine-neutral-capability.md)) |
| The contract of modules | `runplane` | A field or method changes; all modules are in one repository, so all move together |
| The *format* of a module | The file it writes | The same order would give other bytes. Recorded with each Capacity |
| The chart, the Terraform image | What the engine runs | A release of the platform; pinned, and rolled out by placement |

A module reads every format it ever wrote, and renders the format that is recorded with the Capacity. A file is not rewritten because a newer format exists: a new Capacity gets the format that its offering needs, an old one keeps its own until it is released.

### Configuration

```json
{
  "placements": [
    {"name": "aws-dev-eu", "provider": "aws", "account": "111122223333", "region": "eu-west-1", "residency": "eu", "environment": "development"}
  ],
  "offerings": [
    {"kind": "object-storage", "plan": "standard", "module": "crossplane-aws", "placements": ["aws-dev-eu"],
     "description": "…", "settings": {"expire_noncurrent_days": 30}},
    {"kind": "access", "module": "crossplane-aws", "placements": ["aws-dev-eu"], "description": "…", "settings": {}}
  ]
}
```

- Without these two members a2p behaves as today: placement `local`, the plans of the code. An offering of the configuration is made in the second format of its module, with the path above.
- Unknown members, unknown names, a setting the module does not know, two offerings with one kind and plan: refused at startup.
- What a request will write, its settings included, is recorded when it is accepted. A configuration that changes before the delivery changes nothing.
- The name of a placement stands for one provider, cluster, account and region for ever, which a2p records at its first use.
- **Configuration grants nothing.** Not to a2p: rights in a cloud are roles that only the run plane can take. Not to an agent: a placement, and a plan that the code does not have, must be named in its policy, by a command that only an administrator can run and that is
  recorded. Whoever edits the file can offer something; nobody can use it until two other authorities agree.

## Who owns which fact

| Fact | Authority | Copy |
|---|---|---|
| Agent, credentials, policy, reader | PostgreSQL | |
| Kind | The binary and its published schemas | |
| Offering, placement | The configuration of the operator, in Git | |
| Request, owner, key, audit event | PostgreSQL | The record in commit and merge request |
| Decision: module, format, placement, settings | PostgreSQL | The path and the content of the file, from which an import reads them back |
| Desired state | The file on `main` | Dated, in PostgreSQL |
| Acceptance | GitLab | Recorded once seen |
| Execution | The engine: pipeline, Argo CD | Id, revision and times, in PostgreSQL |
| Terraform's state | The bucket of the placement | None. a2p cannot read it |
| Crossplane's object | The cluster | Dated, in PostgreSQL |
| Cloud resource | The cloud | Id and state as evidence, dated |
| Connection details | The provider | Host, bucket, region: known from the order and the placement, not copied. A credential: nowhere in a2p |

New in the database: `module`, `format`, `placement` of a Capacity; the settings of a request; which cluster, account and region a placement is; run, revision and times of an execution, beside the two columns for a pipeline, which stay for a server of the former version; the time of the evidence inside the observation. No table of
modules, no table of operations beside `request`.

### When something is lost

| Lost | What still holds | Way back |
|---|---|---|
| a2p's database | Every resource, every engine | A backup, or `a2p registry import`: the paths on `main` give kind, module and placement |
| A runner, during an apply | The state up to its last save, and its lock | The job is run again: it releases a lock that no job can hold any more, and takes over what exists. The Capacity is `failed` until then, not lost |
| Terraform's state of one Capacity | The resource and every other Capacity | The next execution asks the provider, and takes over what has the `uid` of the Capacity. Nothing else is touched, because a state has one Capacity |
| Crossplane or its cluster | Cloud resources, which it only stops correcting | Rebuild and apply `main`: objects with the same external names adopt what exists. The phase is `unknown` meanwhile. What was being released has no file any more, and the new cluster has no proof of its end: it is `failed`, and is put back and released again |
| The pipelines' list of placements, by a wrong line | Everything | Each file states its account and region, and an execution that finds others fails |
| GitLab, restored from a backup | Everything | Terraform destroys nothing without a commit that removed the file. Argo CD would: it is stopped until `main` was compared with the registry |
| Credentials of a cloud | Resources and workloads | Executions fail, Capacities keep their last state until their evidence is too old |
| An account | What is elsewhere | Its placement is `unknown`; no Capacity is moved |
| A module's former version | | Formats stay readable; a chart or image is pinned and goes back by a commit |
