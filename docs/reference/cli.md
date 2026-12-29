---
title: Command line
description: The commands, configuration and exit codes of the a2p binary.
audience: users
---

# Command line

| Command | Does |
|---|---|
| `a2p serve --config <file>` | Serves agents until SIGTERM or SIGINT, then finishes the requests under way, for at most 50 seconds. Does not start without the module, the format and the placement of every living Capacity, and names what it lacks |
| `a2p database migrate --database <file>` | Applies the missing migrations, each once and whole, and names them. A server's connection that is in its way for 0.4 seconds is ended |
| `a2p database status --database <file>` | Prints the schema's version, the missing migrations and the number of records of each table. Exits with 1 when one is missing |
| `a2p agent …` | [Manages the agents](#a2p-agent) |
| `a2p reader …` | [Manages the readers](#a2p-reader) |
| `a2p capacity …`, `a2p audit` | [Read and release every Capacity](#a2p-capacity-and-a2p-audit), as an administrator |
| `a2p registry import --config <file> --database <file> [--agent <name>=<id>]... [--apply]` | Prints which requests and owners GitLab has and the database lacks, for the server of this configuration, and with `--apply` records them, all or none ([when](../how-to/run-the-database.md#after-a-restore)). What it cannot take goes to stderr, and is no failure. `--agent` says whose the former records are that have a name and no id, when two agents had that name. Refused, like `serve`, for a fault in the configuration, and when a living Capacity needs a module, a format or a placement that is not there |
| `a2p version`, `--version`, `-v` | Prints `a2p <version>` |
| `a2p help`, `--help`, `-h` | Prints the usage |

The version is the one set at link time, else the module version of a
`go install`ed binary, else `dev`.

## `a2p agent`

`<agent>` is a name or an id. Each needs an administrator's connection, with `--database <file>` or the variable
`A2P_DATABASE_URL_FILE`, as `a2p database` does. [How to use them](../how-to/manage-agents.md).

| Command | Does |
|---|---|
| `create --name <name> --owner <text> --profile <address> --policy <file> [--description <text>]` | Records an agent and prints its token, alone on stdout, once. Prints on stderr what the [policy](#policy) opens, as `update` does |
| `list [--json]` | Prints every agent. With `--json`, one object per line |
| `inspect <agent> [--json]` | Prints an agent, its credentials without their tokens, every version of its policy, and its events |
| `update <agent> [--name <name>] [--owner <text>] [--description <text>] [--profile <address>] [--policy <file>]` | Changes what is given. A policy is replaced as a whole, and the command prints the placements that it opens and each plan in it that a2p does not have itself. A new name keeps the agent's id, and so its Capacities |
| `rotate-token <agent> [--overlap <duration>]` | Prints a new token, once, and ends the former ones, at once or after the overlap, `168h` at most |
| `revoke-token <agent> <credential>` | Ends one token at once |
| `suspend <agent>`, `reactivate <agent>` | Refuses its requests with 403 until it is reactivated |
| `revoke <agent>` | Ends all its tokens, for ever |
| `import --config <file>` | Records the agents of a configuration from before the registry, all or none |

A name has 1 to 39 lower-case letters, digits and hyphens, and starts with a letter, but not with `agt-`. A token is recorded
as its SHA-256 digest only.

### Policy

A policy is a JSON object. An unknown field, kind or parameter is refused, and so is an empty list:

| Field | Value |
|---|---|
| `max_open_changes` | Most open merge requests at a time, 5 by default |
| `placements` | The names of the [placements](#placements) where the agent can get something new. Without it, `local` only |
| `kinds` | The kinds the agent may request. `{"namespace": {"max": {"cpu_millicores": 1000}}}` also limits a number; without `max`, the range of the kind applies. `{"redis": {"values": {"plan": ["small"]}}}` allows only these values of a parameter that lists its values; without `values`, all that a2p has itself. `{"postgresql": {"max_capacities": 3}}` limits how many the agent can have at a time |

- **A plan of an [offering](#offerings) must be named** in `values`. No policy without that list has it.
- Everything that a2p offers itself is in `local`. A policy with `placements` and without `local` closes all of it.
- An `attachment` or an `access` is made where its service is, whatever `placements` says.
- `placements` and the values of `plan` are names of the configuration of a server, which these commands do not read. They check the form only. A name that no server has
  opens nothing.
- The policy decides on what is new. A change and a release of what the agent has need neither the plan nor the placement in it.
- For `max_capacities`, from 1 on, each counts that is not `released` or `rejected`, a request that waits for its merge too. One that is below what the agent has ends nothing. Without it there is no
  limit. Replace every server before you use it: an older one does not know it, and accepts more.

## `a2p reader`

A reader reads the [catalog](catalog.md) and is not an agent. `<reader>` is a name or an id, `rdr-…`. Each command needs an administrator's
connection, like `a2p agent`. [How to use them](../how-to/manage-readers.md).

| Command | Does |
|---|---|
| `create --name <name> [--description <text>]` | Records a reader and prints its token, `a2pr_…`, alone on stdout, once |
| `list [--json]` | Prints every reader, revoked ones too. With `--json`, one object per line |
| `inspect <reader> [--json]` | Prints a reader, its credentials without their tokens, and its events |
| `rotate-token <reader> [--overlap <duration>]` | Prints a new token, once, and ends the former ones, at once or after the overlap, `168h` at most. Refused for a revoked reader |
| `revoke <reader>` | Ends the reader and all its tokens, for ever |

A name has the form of an agent's, begins with neither `rdr-` nor `agt-`, and never changes. `create`, `rotate-token` and `revoke` are each an event,
`reader.created`, `reader.credential_created` or `reader.revoked`, with the reader's id: `a2p audit --type` finds them.

## `a2p capacity` and `a2p audit`

They need an administrator's connection, like `a2p agent`. `<id>` is that of the API, such as `namespace.team-a`.
[How to use them](../how-to/read-the-history.md).

| Command | Does |
|---|---|
| `capacity list [--agent <agent>] [--all] [--json]` | Prints the living Capacities, or every one with `--all`: owner, phase, last observation and open request |
| `capacity show <id> [--json]` | Prints every Capacity that ever had this id, each with its owner, the module and the format that made it, its placement, its requests, [their executions](#executions) and its events. With `--json` also the policy that allowed each request, and in `settings` what a [placement](#placements) and an offering added to it |
| `capacity release <id>` | Records a release in the name of the login, and prints its id. A running server submits it as a merge request. Refused while another request is open, and while a living attachment or access of the same agent names the Capacity: the command names them and exits with 1. The login becomes the author of the commit: letters, digits, `_`, `.` and `-` only |
| `audit [--agent <agent>] [--capacity <id>] [--request <request>] [--type <type>] [--since <time>] [--limit <number>] [--json]` | Prints the latest events that match, 100 unless told otherwise, the newest last. A time is such as `2026-12-24T10:00:00Z` |

### Executions

`capacity show` prints the execution that counts for each request, once there is one. Its commit contains that of the request. Until the request has
succeeded or was superseded, another execution can take its place.

| Column | With `--json` | Value |
|---|---|---|
| `EXECUTION` | `run_id` | Of the modules `terraform`, `terraform-aws` and `terraform-gcp`: the number of the pipeline. Of `argocd`, `crossplane`, `crossplane-aws` and `crossplane-gcp`: the commit and the start of Argo CD's operation, or the commit alone when Argo CD had nothing to change |
| `COMMIT` | `run_revision` | The commit of `main` that it worked on. For what has a [state of its own](a2p-terraform.md), the one that the job read, which can be newer than the one that started it |
| `BEGAN`, `ENDED` | `run_began_at`, `run_ended_at` | Of the job, `apply <placement>` or `apply terraform/platform`, or of the operation. `-`, or no member, while the engine does not say. An end can stay unknown: when the request succeeded or was superseded while its execution still ran, and another one is the newest by the next observation |
| `PAGE` | `run_url` | The address of the pipeline. An operation of Argo CD has none |

The events `request.failed` and `request.succeeded` have the same members in `data`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success, or `serve` stopped as asked |
| 1 | `serve` could not start or listen, or cut a request off while stopping; or the command failed. stderr says why, with one line for each fault of the configuration |
| 2 | Usage error: no argument, a missing or unknown one. The usage goes to stderr |

## Connection to the database

The file of `--database` has one connection string, of an administrator
([how to get one](../how-to/run-the-database.md)):

```text
postgres://USER:PASSWORD@HOST:PORT/DATABASE?sslmode=verify-full
```

`sslmode` is required, and is `verify-full` or `disable`. A special character of the password is
percent-encoded. The file is read again for each new connection, and its content is never printed.

## Configuration of `serve`

One JSON file. An unknown field, a missing one or a value that is not allowed stops the start, so
that a typing error cannot lift a limit. It is read once: a change needs a restart, which loses
nothing. `scripts/a2p.sh setup` writes a first one ([how](../how-to/run-the-server.md)).

| Field | Value |
|---|---|
| `listen` | Address and port, such as `127.0.0.1:8443`. Without `tls` it must be loopback |
| `agent_profile_networks` | Networks, such as `["10.20.0.0/16"]`, from which profiles of agents are fetched besides public addresses. Empty by default. One that contains loopback, a link-local address or the address where AWS or Google Cloud gives credentials is refused |
| `metrics_listen` | Address and port of the [metrics](metrics.md), such as `127.0.0.1:9443`: plain HTTP, without a credential. Optional: without it there are none |
| `public_url` | `https://host[:port]`, without a path: what the profile announces |
| `tls.certificate_file`, `tls.key_file` | PEM files. TLS 1.3 only. Optional on loopback, for development |
| `gitlab.url` | `http[s]://host[:port]`, also the start of the addresses given to agents |
| `gitlab.project_id` | The project that gets the merge requests |
| `gitlab.username` | The server's own account. Merge requests of others are ignored |
| `gitlab.token_file` | Its [token](#the-token-for-gitlab), read at each call: a rotation needs no restart |
| `gitlab.token_expires_file` | The day on which that token ends, such as `2027-01-31`, for [the metric](metrics.md#what-the-database-says) and its alert. Optional. Whoever makes the token writes it: the token has no right to read its own end |
| `database.url_file` | The [connection string](#connection-to-the-database) of the server's role, read at each new connection |
| `kubernetes.url`, `kubernetes.ca_file` | The API server and its authority |
| `kubernetes.token_file` | The token of the read-only service account, read at each call |
| `clusters` | [Other clusters](../how-to/add-a-cluster.md) in which placements can be: an object with a [word](#placements) as the name of each, and the three members of `kubernetes` as its value. Two names for one `url` are refused, and so is that of `kubernetes`. Optional |
| `placements`, `offerings` | Lists, both optional: [where](#placements) something can be made, and [what](#offerings) is offered beside the plans that a2p has itself |
| `log_level` | `debug`, `info` (default), `warn` or `error` |

Agents and their policies are not in it: they are [records in the database](../how-to/manage-agents.md).

`HTTP_PROXY` and `HTTPS_PROXY` are ignored: the server calls GitLab, Kubernetes and the profiles
directly.

An example of both lists. `local-b` is an example too: its part of the platform is in this repository, and no server has it before its configuration says so
([how to offer a plan](../how-to/offer-a-plan.md)).

```json
{
  "placements": [
    {"name": "local-b", "provider": "kubernetes", "environment": "development",
     "argocd": {"project": "a2p-local-b", "repository": "http://gitlab.gitlab.svc/root/a2p.git",
                "revision": "3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b"}},
    {"name": "local", "provider": "kubernetes", "environment": "development",
     "argocd": {"project": "default", "repository": "http://gitlab.gitlab.svc/root/a2p.git",
                "revision": "3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b"}}
  ],
  "offerings": [
    {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b", "local"],
     "description": "64 MiB, 256 MiB of storage", "settings": {"memory_mib": 64, "storage_mib": 256}},
    {"kind": "attachment", "module": "argocd", "placements": ["local-b"]}
  ]
}
```

### The token for GitLab

`scripts/a2p.sh setup` makes a fine-grained token of the server's account, for 30 days. It is for the project `root/a2p` only, with these permissions:

| Permission | For |
|---|---|
| `read_repository`, `read_commit` | The files and the commits of `main` and of its own branches |
| `create_commit` | The branch of a request |
| `read_merge_request`, `create_merge_request` | The merge requests |
| `read_pipeline`, `read_job` | The plan of a request, and what applied it |
| `read_job_artifact` | The [document](a2p-terraform.md#document) of a job about a namespace with a state of its own |

The account is a Developer of `root/a2p`, and GitLab lets it be a member of no other project. It can write neither to `main` nor to `pipelines`, where the
[pipeline](harness.md#gitlab-pipeline) is.

### Placements

A placement is a name for a place where a2p can have something made. It has no credential. Where a *word* is asked for, it has 1 to 32 lower-case letters, digits and
hyphens, starts with a letter and does not end with a hyphen.

| Member | Value |
|---|---|
| `name` | A word, once in the list |
| `provider` | `kubernetes`, `aws` or `gcp` |
| `environment` | A word for people, such as `development`. a2p does not use it |
| `cluster` | One of [`clusters`](#configuration-of-serve). Without it, the placement is in the cluster of `kubernetes`, as `local` always is. For a cloud, it is where Crossplane runs, and the pods that use what it makes |
| `account` | For `aws`, 12 digits. For `gcp`, the id of a project: 6 to 30 lower-case letters, digits and hyphens. Refused for `kubernetes` |
| `region`, `residency` | A word each, for `aws` and `gcp`. Refused for `kubernetes`. Of a placement, [agents read](capacity-api.md#a-kind) these two only, with each plan that they would get there. The residency is what you call the region, and nothing checks it: another word is another promise to those who have something there |
| `evidence_max_age` | How old the word of a job may be about what a2p cannot read itself: from `10m` to `168h`, `26h` by default. An older one makes the phase `unknown`, with the reason [`evidence_stale`](capacity-api.md#phases) |
| The name of a module | What that module needs to know of the place. Only `argocd`, `crossplane-aws`, `crossplane-gcp` and `terraform-gcp` read their own |

The member `argocd` is needed for a placement that an offering of the module `argocd` names, `local` too, and the members `crossplane-aws` and `crossplane-gcp` for one that an offering of that module names. It says what a2p
writes into each Application, and has all three:

| Member of `argocd`, `crossplane-aws` or `crossplane-gcp` | Value |
|---|---|
| `project` | The `AppProject` of the Applications |
| `repository` | The `http` or `https` address of the repository with the charts, without a user or a password |
| `revision` | The commit of the charts, with its 40 digits. New Capacities get it, and those that exist [keep theirs](../how-to/roll-out-a-version.md) |

The member `terraform-gcp` is needed for a placement that an offering of that module names. It has `audience`, which the pods of an `access` ask a token for:
`//iam.googleapis.com/projects/NUMBER/locations/global/workloadIdentityPools/POOL/providers/PROVIDER`, or `PROJECT.svc.id.goog` for clusters of GKE. [How to prepare a project](../how-to/prepare-a-gcp-project.md)
gives it as an output.

The member `crossplane-gcp` has two more, and all five are needed: `audience`, the same as that of `terraform-gcp`, and `number`, the number of the project, in quotes. A bucket says its project only by that number, and one with another
number [is not that of the Capacity](../how-to/make-with-crossplane-on-gcp.md#when-something-is-wrong).

- **What is used together is in one cluster.** An `attachment` or an `access` is refused when its namespace is in another cluster than the placement of its service.
- **What is made in `aws` and `gcp` is unproven.** The modules `terraform-aws`, `crossplane-aws`, `terraform-gcp` and `crossplane-gcp` can be configured, and no account of AWS and no project of Google Cloud has seen what they make.
- `local` is always there. Declare it, with the provider `kubernetes`, only to give it an `argocd`. What a2p offers itself does not use that: it has the project `default`, this
  repository in the cluster's GitLab, and `main`.
- A name stands for one place for ever. a2p records provider, account, region and cluster with the first Capacity in it, and does not start when the name gets others later, also when
  no Capacity is left there. The rest can change.

### Offerings

An offering is one plan of a kind, or a kind without plans, with the module that makes it and the placements where it can be made.

| Member | Value |
|---|---|
| `kind` | `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka`, `attachment` or `namespace`; in `aws` and `gcp`, `object-storage` or `access`. No other kind can be offered yet |
| `plan` | A word, and none of the plans that a2p has itself. Not for an `attachment`, an `access` or a `namespace` |
| `module` | `terraform` for a `namespace`, `terraform-aws` or `crossplane-aws` for what is made in `aws`, `terraform-gcp` or `crossplane-gcp` for what is made in `gcp`, `argocd` for the others |
| `placements` | Names of placements, at least one, in the order of preference |
| `description` | What an agent reads of the plan. Not needed for an `attachment`, an `access` or a `namespace` |
| `settings` | Every setting of the kind, as below |

| Setting | Value | Of |
|---|---|---|
| `memory_mib` | 32 to 131072 | `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka` |
| `storage_mib` | 64 to 1048576 | The same |
| `max_connections` | 10 to 1000 | `postgresql`, `mysql` |
| `root_module` | The version of the [root module](a2p-terraform.md#root-module), from 1 on | `namespace`, and with `terraform-aws` or `terraform-gcp` `object-storage` and `access` |
| `expire_noncurrent_days` | 1 to 365: how long a former version of an object is kept | `object-storage` |
| `soft_delete_days` | 7 to 90: how long Google keeps what was deleted, former versions and a released bucket included | `object-storage` in `gcp` |

They are whole numbers. These limits only stop a typing error: whether a service starts with little memory, or whether the pipeline has the root module, a2p does not check. An `attachment` has no setting.

- A new Capacity is made in the first placement of its offering that the agent's [policy](#policy) lists. There is no other criterion.
  When none is open, the answer is 403 `forbidden` for a kind without plans, such as `namespace`, and for the others
  `limit_exceeded`, and names no placement.
- A plan is offered once for each kind, and a `namespace` once. An `attachment` can be offered once for each placement, and an `access` once for each module and placement.
- The offering of a `namespace` takes the place of what a2p offers itself, in every placement: a namespace is then made in its placements only, each with a Terraform
  state of its own. Without one, it is made in `local`, in the state of `terraform/platform/`.
- The placements of one offering of `object-storage` are in one cloud: the interfaces differ, and a program that speaks one cannot use the other.
- A placement with a service must have an offering of `attachment` too, or nobody could use the service. For `local`, a2p has it. One with an `object-storage` must have
  an offering of `access`, by the same module.
- What an offering and its placement say is recorded with the request and written into the file. A later configuration changes nothing that was accepted.

## Health

| Path | Answer |
|---|---|
| `GET /healthz` | 200 while the process serves |
| `GET /servez` | 200 while agents can be served: the server can write to its database, and does not stop. Else 503. For a balancer, since agents can read and get receipts while GitLab is away. A result is reused for a second |
| `GET /readyz` | For people and monitoring. 200 when the database, GitLab, Kubernetes and each further cluster, as `kubernetes/<name>`, accept the server's credentials, else 503 with the one that does not. A result is reused for 5 seconds |

None of them needs a credential: whoever reaches the server can read the names of the clusters.

## Logs

JSON lines on stderr. Every request has a `request` line with `request_id`, `method`, `route`,
`status`, `duration_ms` and `agent`; a call of the catalog (`/catalog/v1/`) has `reader`, the name of
the reader, in the place of `agent`. Every write, accepted or refused, also has a `write` line, the
audit trail: `agent`, `action`, `capacity`, `outcome` and `merge_request`. `outcome` is `submitted`,
`replayed`, `completed` (the server finished an earlier request by itself), the reason why such a request
[was given up](../how-to/run-the-server.md#when-a-request-does-not-reach-gitlab), or the code of
the refusal. An agent can choose the id with the header `Request-Id`. No
token or idempotency key is ever logged.
