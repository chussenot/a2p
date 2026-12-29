---
title: Capacity API
description: The versions, operations, forms, phases and codes of a2p serve, and which rules of UCP are verified.
audience: users
---

# Capacity API

How an agent requests, inspects, changes and releases Capacity through `a2p serve`. The server
writes nothing but a branch and a merge request in GitLab
([ADR-0007](../explanation/decisions/0007-git-only-writes.md)): a person decides, and the
kind's own tool provisions: Terraform a `namespace`, Crossplane a `gitlab-group`, either of them what is in a cloud, and Argo CD the other kinds.

The payloads are defined, for each [version](#versions) of the capability, by the two files of its
directory, which have examples:

| Version | Bodies | Operations |
|---|---|---|
| `2026-12-24` | [`capacity.json`](../ucp/2026-12-24/capacity.json) | [`rest.openapi.json`](../ucp/2026-12-24/rest.openapi.json) |
| `2026-12-25` | [`capacity.json`](../ucp/2026-12-25/capacity.json) | [`rest.openapi.json`](../ucp/2026-12-25/rest.openapi.json) |
| `2027-01-01` | [`capacity.json`](../ucp/2027-01-01/capacity.json) | [`rest.openapi.json`](../ucp/2027-01-01/rest.openapi.json) |

## Every request

The endpoint is the one that `GET /.well-known/ucp` announces: `<public_url>/v1`.

| Header | Value |
|---|---|
| `Authorization` | `Bearer <token>` |
| `UCP-Agent` | `profile="https://..."`, the profile registered for this agent. It must declare UCP `2026-08-25` and `io.github.chussenot.platform.capacity` in one of the [versions](#versions) at least |
| `Idempotency-Key` | On a write: 22 to 255 printable ASCII characters, new for each request |
| `Request-Id` | Optional: 1 to 128 letters, digits, `-`, `_` and `.`, returned and logged |

## Versions

The server has three versions of the capability, side by side at one endpoint
([ADR-0016](../explanation/decisions/0016-capability-versions.md),
[ADR-0023](../explanation/decisions/0023-engine-neutral-capability.md)).

- **An agent gets the latest one that its profile declares**, as the server last read that profile. The server reads it again once the `max-age` of its `Cache-Control` is over,
  after one minute at least and one hour at most. Without a `max-age` it is one minute. Each server reads for itself.
- **It stays at a former one** by not declaring a later one. [How to move](../how-to/move-to-2027-01-01.md) from one to the other.
- **The envelope of every answer names the negotiated version**, and the answer is valid against the files of that version, which never change.

| Version | Came with it |
|---|---|
| `2026-12-24` | The operations, the outcomes and the kinds `namespace`, `gitlab-group` and `cache` |
| `2026-12-25` | The kinds `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka` and `attachment`, `values` and `immutable` of a parameter and `attachable` of a kind in `GET /kinds`, `connection` of an inspected Capacity, the outcome `in_use` |
| `2027-01-01` | The kinds [`object-storage`](#object-storage) and [`access`](#access), which were added to it later. Answers that name no engine and no object of Kubernetes but the Secret of an attachment, a description of each plan, one form for every `connection` |

A kind belongs to a version: one that is added later belongs to `2027-01-01`, whose files do not change for it. To an agent whose profile declares a former
version only, a later kind does not exist: it is not in the kinds, its Capacities are not in the
list, and a request that names it is answered like one that names an unknown kind, a repeated
request included. Nor can it be the service of a new attachment. A refusal that the negotiated version has no code for is answered 403 `forbidden`.

### What differs

What you send, the operations, the phases, the types and statuses of the conditions, the receipts and `change` are the same in all three. This is not:

| | `2026-12-24` | `2026-12-25` | `2027-01-01` |
|---|---|---|---|
| Kinds | 3 | 9 | The same 9, `object-storage`, `access`, and each one that is added |
| `provisioner` of a kind and of a Capacity | Yes | Yes | No |
| `values`, `immutable` of a parameter | No | Yes | Yes |
| What a plan is | | In the `description` of the parameter `plan` | [`plans`](#a-kind) |
| A kind that can be attached | | `"attachable": true` | `"connects_by": "attachment"` |
| [`connection`](#a-connection) of a [service](#services) | | `host`, `port` | `interface`, and `attributes` with both |
| `connection` of an attachment | | `secret` | `interface` and `secret` |
| `source` of a condition and of an event | Yes | Yes | No |
| `resources` of a Capacity and of an event | Yes | Yes | No |
| Kubernetes does not answer | `kubernetes_unavailable` | `kubernetes_unavailable` | `provider_unavailable` |
| GitLab refused a request for good, in the history | `gitlab_refused` | `gitlab_refused` | `change_refused` |
| [`execution`](#a-past-request-and-an-event) of a past request | `pipeline` and `url`, when it was a pipeline | The same | `id`, `began_at`, `ended_at`, whatever it was |
| A release that attachments or accesses prevent | 403 `forbidden` | `in_use` | `in_use` |

A `message`, a `description` and the `content` of a refusal are for people. They can name a system in every version, and can change.

### Words that can be added

These lists grow without a new version. An answer with a word that a client does not know is valid, and the client must accept it:

| List | Can grow in | A word that you do not know |
|---|---|---|
| Reasons, of a phase, a condition, a past request and an event | Every version | Go by the phase, or by the status |
| Types of events | Every version | Leave the event out |
| Kinds | `2027-01-01` | Do not request it. The rest of the list is as before |
| Interfaces of a connection | `2027-01-01` | You have no client for it. Do not guess one from the attributes |
| Attributes of a connection | `2027-01-01` | Leave it out. Look for each one that you need by its name |

Everything else is closed: another member, phase, condition, code or value of `connects_by` comes with another version.

## Operations

| Operation | Does | Answer |
|---|---|---|
| `GET /kinds` | The kinds this agent may request, with its limits | 200 `kinds` |
| `GET /capacities` | Its Capacities on `main` and its open creations, without a phase | 200 `capacities` |
| `POST /capacities` | Requests one: `kind`, `name`, `parameters` | 202 `receipt` |
| `GET /capacities/{id}` | One Capacity with its evidence | 200 `capacity` |
| `GET /capacities/{id}/history` | What this agent asked for under that id, and what became of it | 200 `history` |
| `PUT /capacities/{id}` | Changes one: all the `parameters` | 202 `receipt` |
| `POST /capacities/{id}/release` | Releases one. The body is empty or `{}` | 202 `receipt` |

The id is `<kind>.<name>`. A name has 1 to 40 lower-case letters, digits and hyphens, starts with
a letter and does not end with a hyphen. Of the agents, only the one that requested a Capacity sees it, and it still sees how its last one of that name ended
when the name is another agent's by now. An administrator sees every one from the [command line](cli.md#a2p-capacity-and-a2p-audit), and a reader in the
[catalog](catalog.md).

A receipt means that a merge request exists, and nothing more: read the Capacity to follow it.

### Repeating a request

Repeat a write with the same key and the same bytes whenever its answer is missing, is 503, or is 502 with `Retry-After`: it
gets the receipt of the first time, and there is still one merge request. The same key with
another request is refused with 409. A refusal does not use up its key.

`outcome_unknown` is the one 503 after which the request can be recorded. If it is, the server brings it to GitLab by itself, whether you repeat it or not. Keys never
expire.

### Reading the history

`requests` has the latest 100 requests of this agent for the id, `events` what happened to them and to the Capacity, both the
newest first and also after the end of the Capacity. `limit` (1 to 100, 50 when absent) is the number of events. When there
are more, `next` is there: repeat with `before=<next>`. In
`2027-01-01` a page can have fewer events than `limit`, or none, and still a `next`: what changed in the resources alone is left out.

It has nothing of another agent that had the same name, and does not say who decided in GitLab: an administrator can.

## Forms of `2027-01-01`

The examples are answers of the server in its tests. What a former version says instead is under [What differs](#what-differs).

### A kind

An entry of `GET /kinds`, without its `description`:

```json
{
  "connects_by": "attachment",
  "kind": "redis",
  "parameters": [
    {
      "name": "plan",
      "type": "string",
      "required": true,
      "minimum": 5,
      "maximum": 6,
      "values": ["small", "medium"],
      "immutable": true,
      "description": "The plan, which cannot be changed afterwards.",
      "plans": [
        {"plan": "small", "description": "64 MiB of memory and 512 MiB of storage"},
        {"plan": "medium", "description": "256 MiB of memory and 2048 MiB of storage"}
      ]
    }
  ]
}
```

| Member | Value |
|---|---|
| `description` | For people. Of a service, it ends with the interface and the attributes of its connection |
| `connects_by` | How a workload gets to use a Capacity of this kind. `attachment`: through a Capacity of the kind [`attachment`](#attachment), which has a credential in a Secret. `access`: through one of the kind [`access`](#access), for the identity of a workload, without a credential. Absent when neither is needed |
| `parameters` | `name`, `type`, `required` and `description` of each, and `minimum`, `maximum`, `values` and `immutable` where they apply to this agent. For a `string`, `minimum` and `maximum` are numbers of characters |
| `plans` | Of the parameter `plan` only: for each of its `values`, `plan` and `description` |
| `region`, `residency` of a plan | Where the data of a new Capacity of this agent would be, and the jurisdiction that it stays in. Absent when nothing is promised: only a [placement](cli.md#placements) in a cloud has them |

### A Capacity

`capacity` in the answer to an inspection, here without `change`, the latest merge request:

```json
{
  "conditions": [
    {"type": "Accepted", "status": "True", "reason": "on_main", "message": "The file is on main."},
    {"type": "Applied", "status": "True", "reason": "executed", "message": "Argo CD applied it."},
    {"type": "Available", "status": "True", "reason": "observed", "message": "Every resource matches and works."}
  ],
  "connection": {
    "interface": "redis",
    "attributes": {"host": "redis.a2p-redis-x.svc", "port": 6379}
  },
  "id": "redis.x",
  "kind": "redis",
  "name": "x",
  "observed_at": "2026-12-29T01:11:21Z",
  "owner": "alice",
  "parameters": {"plan": "small"},
  "phase": "ready",
  "reason": "observed"
}
```

The words of `phase`, `reason` and `conditions` are under [Phases](#phases).

### A connection

What a client needs to use a Capacity: references, never a credential. It is in an inspection only, the same in every phase, also before the Capacity is `ready`.

| Member | Value |
|---|---|
| `interface` | What it speaks: `redis`, `postgresql`, `mysql`, `amqp` for a `rabbitmq`, `kafka`; `s3` or `gcs` for an `object-storage`; `aws-role` or `gcp-principal` for an `access`. An attachment has the one of its service |
| `attributes` | Of a [service](#services), `host`, a string, and `port`, a whole number: its address inside the cluster. Of an [`object-storage`](#object-storage), `bucket`, and `region` on AWS. Of an [`access`](#access), `audience`, and `role_arn` on AWS |
| `secret` | Of an attachment. `namespace` and `name` of the [Secret](#attachment) with the credential, and `keys`, the names in its data |

A `namespace`, a `gitlab-group` and a `cache` have no `connection`. An attribute that is added is a string or a whole number too.

### A past request and an event

In `GET /capacities/{id}/history`, `execution` of a request says that it was executed, and when, whichever tool did it:

```json
{"began_at": "2026-12-24T10:01:00Z", "ended_at": "2026-12-24T10:01:30Z", "id": "1"}
```

It is absent while nothing did, and `began_at` and `ended_at` are absent until they are known. The `id` is for the people who run the platform, and says nothing to a program.

An event has an `id`, `at`, when it was recorded, and a `type`. `request`, `from`, `to`, `reason`, and `conditions`, those that changed, are there when they apply:

```json
{
  "id": 35,
  "at": "2026-12-29T01:11:20Z",
  "type": "capacity.observed",
  "request": "req-4dae6334d0b24e8aa6f767dbd9cd959c",
  "conditions": [
    {"type": "Available", "status": "True", "reason": "observed", "message": "Every resource matches and works."}
  ]
}
```

## Kinds

| Kind | Provisioned by | Parameters | Release destroys |
|---|---|---|---|
| `namespace` | Terraform | `cpu_millicores` 100 to 4000, `memory_mib` 128 to 8192, `pods` 1 to 50 | The namespace `a2p-ns-<name>` and everything in it |
| `gitlab-group` | Crossplane | `description`, 1 to 200 characters: letters, digits, spaces and `,.()'_-`, starting with a letter or a digit | The private group `a2p-group-<name>` and its projects, once GitLab's own delay has passed |
| `cache` | Argo CD | `memory_mib` 16 to 256 | The Redis `cache.a2p-cache-<name>.svc:6379` and everything it holds |
| `redis` | Argo CD | `plan`, which a change cannot change: `small` (64 MiB of memory, 512 MiB of storage) or `medium` (256 MiB, 2048 MiB) | The Redis `redis.a2p-redis-<name>.svc:6379`, its keys, its volume and its users: nothing of them can be restored |
| `postgresql` | Argo CD | `plan`, which a change cannot change: `small` (256 MiB of memory, 1024 MiB of storage, 30 connections) or `medium` (1024 MiB, 4096 MiB, 100) | The PostgreSQL `postgresql.a2p-pg-<name>.svc:5432`, its database `app`, its volume and its roles: nothing of them can be restored |
| `mysql` | Argo CD | `plan`, which a change cannot change: `small` (512 MiB of memory, 2048 MiB of storage, 30 connections) or `medium` (1536 MiB, 8192 MiB, 100) | The MySQL `mysql.a2p-mysql-<name>.svc:3306`, its database `app`, its volume and its accounts: nothing of them can be restored |
| `rabbitmq` | Argo CD | `plan`, which a change cannot change: `small` (384 MiB of memory, 1024 MiB of storage) or `medium` (1024 MiB, 4096 MiB) | The RabbitMQ `rabbitmq.a2p-rmq-<name>.svc:5672`, its queues, its messages, its volume and its users: nothing of them can be restored |
| `kafka` | Argo CD | `plan`, which a change cannot change: `small` (768 MiB of memory, 2048 MiB of storage) or `medium` (2048 MiB, 8192 MiB) | The Kafka `kafka.a2p-kafka-<name>.svc:9092`, its topics, its messages, its volume and its users: nothing of them can be restored |
| `attachment` | Argo CD | `service`, the id of one of the agent's [services](#services), as `redis.orders`; `namespace`, the name of one of its `namespace` Capacities; `alias`, 1 to 20 lower-case letters, digits and hyphens; `rotation` 1 to 1000000, which only goes up. A change cannot change the three first | The user `att_<name>` of the service and its password, in the Secret `a2p-att-<alias>` of the namespace `a2p-ns-<namespace>`. The data of the service stays |
| [`object-storage`](#object-storage) | Terraform or Crossplane, as the operator chose | `plan`, which a change cannot change: one that the operator offers. a2p has none itself | The bucket, and only when it is empty |
| [`access`](#access) | What made its service | `service`, the id of one of the agent's Capacities that connect by access, as `object-storage.stems`; `namespace`, the name of one of its `namespace` Capacities; `service_account`, 1 to 63 lower-case letters, digits and hyphens, starting and ending with a letter or a digit; `role`, `read-only` or `read-write`. A change can change `role` only | The role on AWS, the grant on the bucket on Google Cloud. The data of the service stays |

The plans of this table, `small` and `medium`, are those of a2p itself, and so are the numbers of this page that depend on a plan. The operator can
[offer others](../how-to/offer-a-plan.md). `GET /kinds` lists the plans that this agent can have, in `values` of the parameter `plan`, and says [what each of them is](#what-differs). No answer names the
place where a Capacity is made, and a request that names one is `invalid_parameters`.

**A `cache` has no password and no network restriction.** Every pod of the cluster can read and
write it: keep no secret in it. It is reachable inside the cluster only, keeps nothing on disk,
and evicts the least recently used keys when it is full. A change of its memory empties it and
interrupts it for some seconds.

Argo CD applies every kind that Terraform does not make from GitLab's `main`, which it reads every 30 seconds. Until it
has read a merge, the phase is `provisioning`, or `releasing` for a release, with the reason
`awaiting_execution`.

After `released`, GitLab keeps a group, renamed, until the date of its own removal; the name can be
requested again at once.

### Services

The kinds `redis`, `postgresql`, `mysql`, `rabbitmq` and `kafka` are services in the cluster: an attachment can name one. The [`connection`](#a-connection) of an
inspected one has its address. Only the users of its [attachments](#attachment) can log in. What is said here holds for each of them:

| Property | Value |
|---|---|
| Availability | One pod with one volume. No plan has a second pod, or a backup |
| Network | **Every pod of the cluster can reach the port**: a NetworkPolicy has no effect on this cluster. a2p does not encrypt the connection. The password is the only protection |
| Storage | The volume keeps the data and the users when the pod is replaced. The size of the plan is what is asked of the cluster's storage class. **The one of the kind cluster does not enforce it**: there, a service can fill the node's disk, which stops every service |
| A full volume | It stops a `postgresql`, a `mysql`, a `rabbitmq` or a `kafka` until an operator [enlarges or empties it](../how-to/run-the-server.md#if-the-volume-of-a-service-is-full) |
| A pod that does not start, or stops | The phase stays `reconciling`, not `degraded`, until the pod starts or the service is released |
| A rotation while every connection is in use | Of a `postgresql` or a `mysql`, when other attachments use them all: the new password cannot be tried, so the attachment is `reconciling`, then `degraded`, and the former password is refused. Free a connection, then request another rotation |
| Version | The tag of `image:` in `platform/<kind>/values.yaml` |

### `redis`

| Property | Value |
|---|---|
| Users | Those of the attachments. Redis's own user `default` is off |
| Commands | All but those that administer, such as `ACL`, `CONFIG`, `SHUTDOWN` and `MONITOR`, which get `NOPERM`. `DEBUG` is refused too |
| Memory | That of the plan is for the data. When it is full, writes are refused and nothing is evicted |

### `postgresql`

| Property | Value |
|---|---|
| Database | `app`, the only one that the user of an attachment can connect to |
| User | It acts as the role `app_owner`, which can create everything in `app` but not change the database itself. So every attachment has the same rights there, and what one creates stays when it is released: also a trigger or a function, which then runs with the rights of whoever uses the table. It cannot make a role. The superuser `postgres` can connect from inside the pod only |
| Connections | Those of the plan, for all the attachments together: 30 or 100. `SHOW max_connections` answers 3 more, which PostgreSQL keeps for its superuser |
| Memory | That of the plan is the limit of the pod. A quarter of it is the shared buffers |

### `mysql`

| Property | Value |
|---|---|
| Database | `app`. The user of an attachment has every right in it and none elsewhere: it cannot make an account |
| Administrator | `root`, which can connect from inside the pod only |
| Connections | Those of the plan, for all the attachments together: 30 or 100 |
| After the release of an attachment | Its tables stay and work. A view, a routine, a trigger or an event that it made fails until it is made again through another attachment, and such a trigger fails the writes to its table: MySQL runs them as the user that made them |
| TLS | MySQL offers it with a certificate that it made itself. a2p gives no way to verify it, so it does not prove whom the client talks to. A client that refuses TLS must ask for the server's public key: `mysql --ssl-mode=DISABLED --get-server-public-key` |
| Own password | A user that changes it must give the former one (`REPLACE`). The next rotation makes another one |
| Open XA transaction | One that was prepared stays after the release of its attachment, with its locks, until `XA ROLLBACK` |
| Turned off | The binary log, the performance schema and the X protocol |
| Memory | That of the plan is the limit of the pod. A quarter of it is the InnoDB buffer pool |

### `rabbitmq`

| Property | Value |
|---|---|
| Protocol | AMQP 0-9-1 and 1.0. The management interface and every other plugin are off |
| Virtual host | `/`. The user of an attachment may configure, write and read everything in it. It has no tag, so it administers nothing |
| Administrator | `rabbitmqctl` inside the pod. The user `guest` does not exist |
| Memory | That of the plan is the limit of the pod. **RabbitMQ stops accepting messages when it uses 40 percent of it**, 153 or 409 MiB, until enough of them were consumed |
| When the pod is replaced | Durable queues stay, with their persistent messages. Other messages are lost |
| After the release of an attachment | The queues and their messages stay |

### `kafka`

| Property | Value |
|---|---|
| Login | `SCRAM-SHA-512` over `SASL_PLAINTEXT`, and no other |
| User | It may do everything with every topic, group and transactional id, and nothing with the broker itself or with other users |
| Kafka's own topics | A user may delete `__consumer_offsets`, as every topic. Rotations and groups can then fail, and a2p does not repair it: leave the topics that begin with `__` alone |
| Topics | A first message does not create one: create it before. Each has one copy, as there is one broker: a replication factor above 1 is refused |
| Messages | Kept for seven days, whatever their size, in segments of 64 MiB. A topic can have a retention of its own: give it one when seven days can fill the volume |
| Connections | The broker serves one for 30 seconds at most after its last authentication, and closes one that asks nothing for 30 seconds. A client authenticates again by itself, or connects again |
| After a rotation | Kafka closes no connection on demand. One that was opened with the former password is served for 30 seconds at most, and none is left after a minute. A client that began a login before the rotation and ends it later is served for these 30 seconds once. A login with the former password is refused at once |
| After the release of an attachment | A connection that is still open is refused every topic and group. When an attachment of the same name is made again within 30 seconds, that connection has its rights back, for what is left of its 30 seconds. The topics and their messages stay |
| Memory | That of the plan is the limit of the pod. Half of it is the heap of the broker |

### `attachment`

An `attachment` gives the pods of one `namespace` of an agent a user and a password of one of its [services](#services)
([why it is a Capacity](../explanation/decisions/0014-services-and-attachments.md)). Several can name one service, each with its own user.

Its `connection` is a reference to the Secret that has the credential, never the credential, which a2p cannot read:

```json
{
  "interface": "redis",
  "secret": {
    "namespace": "a2p-ns-team-a",
    "name": "a2p-att-cache",
    "keys": ["host", "port", "username", "password", "url", "rotation"]
  }
}
```

In `2026-12-25`, there is `secret` only.

| Key of the Secret | Has |
|---|---|
| `host`, `port` | The address of the service inside the cluster |
| `username` | `att_<name>`, with the name of the attachment |
| `password` | 64 hexadecimal digits, made in the cluster |
| `rotation` | The rotation that this password was made for |

The other keys depend on the kind of the service. `url` is the address with the user and the password:

| Service | `url` | Besides |
|---|---|---|
| `redis` | `redis://<username>:<password>@<host>:6379` | |
| `postgresql` | `postgresql://<username>:<password>@<host>:5432/app` | `database`: `app` |
| `mysql` | `mysql://<username>:<password>@<host>:3306/app` | `database`: `app` |
| `rabbitmq` | `amqp://<username>:<password>@<host>:5672/%2F` | `vhost`: `/` |
| `kafka` | None: the Secret has no such key | `bootstrap`: `<host>:9092`, `mechanism`: `SCRAM-SHA-512`, `protocol`: `SASL_PLAINTEXT` |

The name of an attachment to a `mysql` has at most 28 characters: a longer one is `invalid_parameters` at `$.name`.

**What it names.** Its `service` and its `namespace` must be
merged, have the agent's id as the owner of their file on `main`, and have no release that is
requested or merged: otherwise the outcome is `invalid_parameters` at that parameter, with one
message whatever the cause, `service` first. A file from before the registry names its agent
and not its id: any merged change of that Capacity writes the id. A `namespace` that is in another
cluster than the service is `invalid_parameters` too, at `$.parameters.namespace`, and the content
says so: take another namespace, or ask the owner, as no request chooses a cluster. One alias in one namespace is
one Secret, so a second attachment of the agent with both is `invalid_parameters` at
`$.parameters.alias`. A rotation checks none of this again. While an attachment lives, from the
acceptance of its creation until its end was observed, a release of its service or of its
namespace is `in_use`.

**Rotation.** A change with a greater `rotation` makes another password for the same user. The service refuses the former one at once,
and closes what it had opened, but for a `kafka`, which serves it for [30 seconds at most](#kafka). The Secret has the new one some seconds later, for a `rabbitmq` about 20.
A `postgresql` or a `mysql` also ends the logins that are in progress at that moment, those of other attachments too: they work when they are tried again. The data of the service stays. A lower `rotation` is `invalid_parameters` at
`$.parameters.rotation`, the same one is `no_change`.

**Phases.** Once its Application is as `main` says, the phase and the message of the condition `Available` are the first of these that applies:

| Phase | Message | Means |
|---|---|---|
| `reconciling` | `Argo CD has not looked at the attachment since its last change.` | Merged a moment ago |
| `degraded` | `Argo CD: …` | Kubernetes refused an object, or Argo CD could not make them. The service or the namespace is not there, or is another agent's |
| `reconciling` | `Argo CD is installing the attachment: …` | Its Secret and its rights are being made |
| `reconciling` | `Argo CD: …` | The credential is being made, attempts after a failure included. They end after about 4 minutes when each fails at once, 16 at most |
| `degraded` | `Argo CD repaired this attachment without delivering its credential: request another rotation` | Something of it was deleted or changed by hand. The Secret can be empty |
| `degraded` | `Argo CD: …` | Every attempt failed, for example because the service did not answer. The former credential still works, unless an attempt stopped after the service had the new password |
| `ready` | `Every resource matches and works.` | The credential of this rotation was delivered, and a login with it worked |
| `reconciling` | `Argo CD has not delivered the credential of this rotation yet.` | |

`ready` does not say that the Secret still has that credential: the server does not notice a Secret whose data was changed
by hand, or a user that was dropped in the service. A greater `rotation` delivers another password.

**Release.** The phase is `releasing` until the user was dropped in the service and its connections were closed, which a `kafka` does [a minute later at most](#kafka). The Secret goes first.
Until `released`, someone who kept the password can still use it: usually for less than a minute, and for 16 minutes at most when
it is released while Argo CD still tries to deliver it, if the service answers.
While the service does not answer, Argo CD tries again without end, and what the attachment names stays `in_use`. When the
service is gone for good, [an operator ends it](../how-to/run-the-server.md#end-an-attachment-that-cannot-be-removed).

### `object-storage`

A bucket in a cloud, for objects. **Unproven**: no account of AWS and no project of Google Cloud has seen one. It exists only where the operator [offers a plan](../how-to/offer-a-plan.md) of it.
Only pods with an [`access`](#access) can use it: [how](../how-to/use-object-storage.md).

| Property | Value |
|---|---|
| Name of the bucket | `a2p-os-<name>-` and 12 digits that are this Capacity's own: a later one with the same name has another bucket |
| Place | `region` and `residency` of the plan, in `GET /kinds` |
| Who can reach it | The pods with an access, over TLS. Every kind of public access is blocked |
| Encryption | At rest, with keys that the cloud keeps |
| Objects | They stay until somebody deletes them. An upload in parts that was not finished goes after 7 days |
| Former versions | An object that is overwritten or deleted keeps its former version for the days of the plan. There is no other backup |
| Size | a2p sets no limit |

A plan is in one cloud, and its description says what is different there:

| | AWS | Google Cloud |
|---|---|---|
| `interface` | `s3` | `gcs`: Cloud Storage, which a client for S3 cannot use |
| `attributes` | `bucket`, `region` | `bucket` |
| Name of the Capacity | Any | Not one with `google` in it, or something like it: [Google refuses such a bucket](https://docs.cloud.google.com/storage/docs/buckets#naming) |
| Who can delete former versions | No access can | Every access with `read-write` |
| A former version that was deleted, or has expired | Is gone | Google keeps it for the days of soft delete that the plan says, and it is paid for. Nobody can read it meanwhile, but it can be [brought back](../how-to/use-object-storage.md#bring-back-what-was-deleted) |
| After `released` | Nothing is left | Google keeps the empty bucket, and what was deleted in it, for these days too |

Its `connection`, on AWS and on Google Cloud:

```json
{"interface": "s3", "attributes": {"bucket": "a2p-os-stems-3f9a1c20b7e4", "region": "eu-west-1"}}
```

```json
{"interface": "gcs", "attributes": {"bucket": "a2p-os-stems-3f9a1c20b7e4"}}
```

**Made again.** When somebody deletes the bucket in the cloud, what happens depends on the tool. The phase says it, or the message of the condition `Available`:

| Made by | After the bucket was deleted |
|---|---|
| Crossplane | It makes an empty one with the same name. The phase is `ready`, and the message goes on after `Every resource matches and works.`: `It was made again (<time>), because it had been removed: nothing that it held is left.` The message stays until the file on `main` changes. An event `capacity.observed` of the history has that condition, and stays. Neither is there when the server had not yet seen the former bucket work |
| Terraform | `drifted`. It is not made again: release it, and request another one |

On Google Cloud, somebody else can then make a bucket of that name, in a project of their own. Neither the storage nor an access to it stays `ready` once the tool has looked, which Terraform does once a day: stop the pods that
use it, and release both.

**Release.** The bucket is removed only when it has no object, no former version and, on AWS, no delete marker. Otherwise nothing is removed, the phase is `failed` with the reason
`release_failed`, and the name is not free. The release is tried again by itself, and ends once the bucket is empty: when the objects were deleted
[before the release](../how-to/use-object-storage.md#release-it) and the last former version has expired or was deleted, or when
[an administrator has emptied it](../how-to/empty-a-bucket.md).

On Google Cloud, the merge request of the release says what stays, and so does the condition `Available` once the phase is `released`:
`Google keeps the bucket and what was deleted in it for 30 days, and it is paid for until then.`

### `access`

The use of an [`object-storage`](#object-storage) by the pods that run as one ServiceAccount of one `namespace` of the agent. **Unproven**, as the storage.
There is no key and no Secret: a pod exchanges the token of its ServiceAccount for a session in the cloud, with what the `connection` says. On AWS and on Google Cloud:

```json
{
  "interface": "aws-role",
  "attributes": {
    "role_arn": "arn:aws:iam::111122223333:role/a2p/aws-dev-eu/a2p-acc-encoder-77b0e4159c2d",
    "audience": "sts.amazonaws.com"
  }
}
```

```json
{
  "interface": "gcp-principal",
  "attributes": {
    "audience": "//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster"
  }
}
```

| | AWS | Google Cloud |
|---|---|---|
| Who the pod is | The role `role_arn`, which it takes | Its own ServiceAccount, which has a grant on the bucket. There is nothing to take |
| `audience` | The one that the token must have | The same. With `PROJECT.svc.id.goog`, the cluster is one of GKE, and [a pod needs no token of its own](../how-to/use-object-storage.md#on-google-cloud-in-gke) |
| `read-only` allows | To list the objects and to read them, and to read a former version when its number is known | To list and to read objects and former versions |
| `read-write` allows | That, and to write and delete objects, in parts too | That, and to write and delete objects, in parts too, and to delete former versions |
| Neither allows | To list or delete former versions, or to change the bucket | To read the settings of the bucket or to change them, or to [make a signed URL](https://docs.cloud.google.com/iam/docs/federated-identity-supported-services) |
| A session lasts | One hour at most | In GKE, one hour [by default](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity#token-lifetime) |
| Names of the namespace and the ServiceAccount | Any | 97 characters together at most, outside GKE. a2p accepts longer ones, but no grant is made: the access never becomes `ready` |

**What it names.** Its `service` and its `namespace` follow the rules of an [attachment](#attachment), with the same refusals: each must be merged, be of the agent, and have no release under way.
Both are `in_use` while the access lives. The ServiceAccount need not exist: a2p does not make it, and does not look for it. A second living access of the agent with the same service, namespace
and `service_account` is `invalid_parameters` at `$.parameters.service_account`, whose content names the first one: change its `role` instead.

**Where it is made.** Where its service is, by the same tool, whatever the policy says of placements.

**Phases.** `ready` says that the role or the grant is in the cloud as `main` says, and on Google Cloud that the grant of a former `role` is gone. It does not say that a pod has used it. An access whose namespace is gone or
belongs to another agent is `drifted`, with
`The namespace of this access is gone or belongs to another agent, whose pods could use it: it must be released.`

**Change and release.** After a release or a change to `read-only`, how long a session that a pod already has keeps its former rights was not measured. Of Google Cloud, Google says that a change of rights acts
[after 2 minutes typically, and after 7 or more at times](https://docs.cloud.google.com/iam/docs/access-change-propagation). So a pod can also be refused for some minutes after the access is `ready`.

## Phases

The server observes every Capacity by itself, in GitLab and in the live resources: every 5 seconds after a change,
then less and less often, up to once a minute. An answer is the last observation, and `observed_at` says when it began. Reading more often than that
shows nothing new.

The server learns of a merge within about 5 seconds. From then on the phase is `provisioning` or `releasing`, until an observation has seen more: `ready` with
`change.state` `merged` means the merged parameters.

When GitLab does not answer, the last observation stays. After 3 minutes the phase is `unknown` with the reason `observation_stale`, and each condition is
`Unknown`, with its last status in the message; the parameters stay as last seen. When Kubernetes does not answer, the phase is `unknown`
with the reason `provider_unavailable`.

What the server cannot read itself, it knows from the last job that looked. `observed_at` is then the time of that look. Once it is older than the
[placement](cli.md#placements) allows, the phase is `unknown` with the reason `evidence_stale`, and the conditions `Applied` and `Available` say `The last evidence is of <time>. It was <status> then: <message>`.
This is so for what Terraform makes in a cloud, which only its jobs can read. Everything else is read live.

| Phase | Reason | Means |
|---|---|---|
| `requested` | `awaiting_merge` | The merge request of the creation is open |
| `rejected` | `closed_without_merge` | It was closed without being merged |
| `provisioning` | `awaiting_execution`, `executing` | Merged, not applied yet |
| `reconciling` | `awaiting_provider` | Applied, and the provider has not reported success yet |
| `ready` | `observed` | Every resource was read, matches `main` and works. The message of `Available` also says when a bucket [was made again](#object-storage), empty |
| `degraded` | `provider_error` | Every resource matches, and the provider reports an error |
| `drifted` | `differs_from_main` | Applied, then changed or deleted outside git. Not repaired by the server |
| `failed` | `execution_failed`, `execution_canceled` | The execution failed or was canceled |
| `failed` | `partially_applied` | It failed, and some resources match |
| `failed` | `release_failed` | The removal was not executed, and some resources are left. So it is for a bucket that [is not empty](#object-storage) |
| `releasing` | `awaiting_provider`, or a reason of the condition `Applied` | The removal is merged, and something is left or not executed |
| `released` | `resources_gone` | The removal was executed and nothing is left |
| `released` | `place_taken` | Another Capacity has the name since, and nobody looked at what is left |
| `unknown` | `provider_unavailable` | Kubernetes did not answer, or refused the server. **`kubernetes_unavailable`** in `2026-12-24` and `2026-12-25`, in the [catalog](catalog.md) and on the [command line](cli.md#a2p-capacity-and-a2p-audit) |
| `unknown` | `execution_unknown` | The resources do not match, and whether `main` was applied is not known |
| `unknown` | `observation_stale` | The last observation is too old |
| `unknown` | `evidence_stale` | What a job saw is too old |
| `unknown` | `not_observed` | Nobody has looked yet |

`failed` is not final: the phase follows the evidence when the owner runs the job again. A change or
a release that is not merged leaves the phase as it is: see `change`.

Three conditions carry the evidence:

| Condition | Is `True` when | Reason |
|---|---|---|
| `Accepted` | The file is on `main` | `on_main`, else `not_on_main` |
| `Applied` | `main` was executed | `executed`, else `awaiting_execution`, `executing`, `execution_failed`, `execution_canceled` or `execution_unknown`. That of the phase while the creation is not merged |
| `Available` | The resources work | That of the phase |

`observation_stale` and `not_observed` are also the reason of all three conditions, `evidence_stale` and `place_taken` of the last two, which are then `Unknown`.

Before `2027-01-01`, each condition also has its `source`, and `resources` of the Capacity lists each resource as `matching`, `different`, `absent` or `unknown`.

In the history, a request that was given up is `not_submitted`, with the reason `main_changed`, `agent_inactive`, `branch_altered` or `change_refused`,
which is `gitlab_refused` before `2027-01-01` ([what they mean](../how-to/run-the-server.md#when-a-request-does-not-reach-gitlab)). An event has other reasons too, such as why a Capacity ended.

`change` is the latest merge request: its state,
its `plan` (`none`, `running`, `passed` or `failed`) and, while it is open, its `mergeability`
(`mergeable`, `needs_rebase`, `conflict`, `checking` or `blocked`).

## Outcomes

A request that was understood and cannot be satisfied is answered with **200**, as UCP asks:
`ucp.status` is `error`, and `messages` says why. Test that field, not the HTTP status alone.

| Code | Means |
|---|---|
| `invalid_parameters` | A field is unknown, missing, of another type, out of range or not a value that the kind lists, or a change would change a parameter that is `immutable`, or an attachment or an access names what is not a merged Capacity of the agent, or an alias that another of its attachments has in the namespace, or a ServiceAccount that has an access to that service. `path` names it |
| `limit_exceeded` | Above this agent's limit, or a value that its policy does not list, or one more of a kind than it may have at a time. The content states the limit or the allowed values |
| `change_in_progress` | The Capacity has an open merge request |
| `too_many_changes` | The agent has too many open merge requests |
| `no_change` | The parameters are already those of `main` |
| `in_use` | From `2026-12-25` on. A release of a Capacity that living attachments or accesses of the agent name as their service or their namespace. The content has their ids: release them first. Of those whose kind only a later version has, it says how many there are. It rests on the registry alone, so it lasts until a server has observed their end. To an agent whose profile declares `2026-12-24` only, the answer is 403 `forbidden`, whose content says why and names none of them |
| `name_unavailable` | In use, or its resources or its removal are not finished. Of a `namespace`, also when a living access of another agent still names a former one |
| `already_released` | Nothing to change or release any more |
| `not_found` | No such Capacity for this agent |
| `capabilities_incompatible` | The profile does not declare the capability in a version the server has |

The first six can be corrected (`recoverable`); the others cannot (`unrecoverable`).

## Errors

An object with `code` and `content`.

| Status | Code |
|---|---|
| 400 | `invalid_request`, `invalid_profile_url` |
| 401 | `unauthorized` |
| 403 | `forbidden`: the kind is not in the policy or not in the negotiated version, or has no plan and is in no [placement](cli.md#placements) of the policy, the profile is another agent's, or the refusal has no code in the negotiated version |
| 404, 405 | `not_found`, `method_not_allowed` |
| 409 | `idempotency_key_reused` |
| 413, 415 | `body_too_large` (64 KiB), `unsupported_media_type` |
| 422 | `profile_malformed`, `version_unsupported` |
| 424 | `profile_unreachable` |
| 500 | `internal_error` |
| 502 | `upstream_refused`. With `Retry-After`: a system refuses the server. GitLab does so for about a minute, at most two, each time the platform [renews the server's token](../how-to/run-a2p-in-the-cluster.md#renew-the-credentials). Repeat with the same key. When it lasts longer the owner must act, and [an alert](../how-to/answer-an-alert.md#a2pcredentialisrefused) says so. Without `Retry-After`: GitLab did not take this request, and repeating it with the same key changes nothing. The [history](#reading-the-history) has the reason |
| 503 | `upstream_unavailable`; `outcome_unknown`: the write may have happened. Repeat with the same key |

## What of UCP is verified

UCP `2026-08-25`, REST only. Capacity is not commerce, so the server declares no `dev.ucp.*`
capability, no payment handler and no signature.

Passing these tests is not a certification.

| Rule | Verified by |
|---|---|
| The profile and every kind of answer are valid against the official JSON schemas of the tag `v2026-08-25` and the published ones of the negotiated version | `scripts/ucp_test.sh`, with the answers of the tests `TestSamples`, once per version |
| The files of `2026-12-24` and `2026-12-25` are those that were released | `TestFormerVersionUntouched` in `internal/ucp` |
| The latest common version is negotiated, and a former one hides what came later | `TestNegotiate` in `internal/ucp`; `TestNegotiatedVersion`, `TestLaterKindHidden`, `TestRefusalTheVersionCannotName` in `internal/server` |
| `2027-01-01` says the same state as `2026-12-25`, without the engine | `TestNeutralAnswers` in `internal/server` |
| A kind that is added belongs to `2027-01-01` only, with a connection that no former version can say | `TestKindAfterTheNeutralVersion` in `internal/server` |
| The authority of the schema addresses, by UCP's algorithm | `scripts/ucp_test.sh` |
| Discovery as UCP's own suite checks it, by the 3 tests of its suite `core`, with the addresses below excepted | `scripts/e2e.sh`, on the running server |
| The profile, its caching, the envelopes | `TestProfile`, `TestProfileCaching`, `TestEnvelopes` in `internal/ucp` |
| `UCP-Agent`, negotiation, unreachable profiles, private addresses | `TestAgentProfile`, `TestNegotiate`, `TestProfileUnreachable`, `TestSpecialUseAddress` in `internal/ucp` |
| One token per profile, checked before anything else | `TestAuthentication` in `internal/server` |
| A replay gets the same answer, another request with its key gets 409 | `TestReplay` in `internal/server` |

Not verified, or known to differ:

- The schema and specification addresses answer only once GitHub Pages is enabled for this
  repository. GitHub Pages then sends `max-age=600` without `public`, which UCP requires.
- Plain HTTP is possible on loopback, for development. UCP asks for HTTPS everywhere.
- The authority of the schemas that an agent's profile declares is not checked, which UCP
  recommends. They are never fetched.
- MCP, A2A, embedded transports, signatures and webhooks are not implemented.
