---
title: Capacity API
description: The operations, phases and codes of a2p serve, and which rules of UCP are verified.
audience: users
---

# Capacity API

How an agent requests, inspects, changes and releases Capacity through `a2p serve`. The server
writes nothing but a branch and a merge request in GitLab
([ADR-0007](../explanation/decisions/0007-git-only-writes.md)): a person decides, and the
kind's own tool provisions: Terraform a `namespace`, Crossplane a `gitlab-group`, Argo CD the other kinds.

The payloads are defined, for each [version](#versions) of the capability, by the two files of its
directory, which have examples: [`capacity.json`](../ucp/2026-12-24/capacity.json) and
[`rest.openapi.json`](../ucp/2026-12-24/rest.openapi.json) of `2026-12-24`,
[`capacity.json`](../ucp/2026-12-25/capacity.json) and
[`rest.openapi.json`](../ucp/2026-12-25/rest.openapi.json) of `2026-12-25`.

## Every request

The endpoint is the one that `GET /.well-known/ucp` announces: `<public_url>/v1`.

| Header | Value |
|---|---|
| `Authorization` | `Bearer <token>` |
| `UCP-Agent` | `profile="https://..."`, the profile registered for this agent. It must declare UCP `2026-08-25` and `io.github.chussenot.platform.capacity` in `2026-12-24`, in `2026-12-25` or in both |
| `Idempotency-Key` | On a write: 22 to 255 printable ASCII characters, new for each request |
| `Request-Id` | Optional: 1 to 128 letters, digits, `-`, `_` and `.`, returned and logged |

## Versions

The server has two versions of the capability
([ADR-0016](../explanation/decisions/0016-capability-versions.md)). It negotiates the latest one
that the agent's profile declares, as it last read that profile: it reads it again after the time
the profile may be cached, an hour at most. The envelope of every answer names the negotiated
version, and the answer is valid against the files of that version, which never change.

| Version | Came with it |
|---|---|
| `2026-12-24` | The operations, the outcomes and the kinds `namespace`, `gitlab-group` and `cache` |
| `2026-12-25` | The kinds `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka` and `attachment`, `values` and `immutable` of a parameter and `attachable` of a kind in `GET /kinds`, `connection` of an inspected Capacity, the outcome `in_use` |

A kind belongs to the version that came with it. To an agent whose profile declares a former
version only, a later kind does not exist: it is not in the kinds, its Capacities are not in the
list, and a request that names it is answered like one that names an unknown kind, a repeated
request included. A refusal that the negotiated version has no code for is answered 403 `forbidden`.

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

Repeat a write with the same key and the same bytes whenever its answer is missing or is 503: it
gets the receipt of the first time, and there is still one merge request. The same key with
another request is refused with 409. A refusal does not use up its key.

`outcome_unknown` is the one 503 after which the request can be recorded. If it is, the server brings it to GitLab by itself, whether you repeat it or not. Keys never
expire.

### Reading the history

`requests` has the latest 100 requests of this agent for the id, `events` what happened to them and to the Capacity, both the
newest first and also after the end of the Capacity. `limit` (1 to 100, 50 when absent) is the number of events. When there
are more, `next` is there: repeat with `before=<next>`.

It has nothing of another agent that had the same name, and does not say who decided in GitLab: an administrator can.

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
| `attachment` | Argo CD | `service`, the id of one of the agent's Capacities of a kind that is `attachable`, as `redis.orders`; `namespace`, the name of one of its `namespace` Capacities; `alias`, 1 to 20 lower-case letters, digits and hyphens; `rotation` 1 to 1000000, which only goes up. A change cannot change the three first | The user `att_<name>` of the service and its password, in the Secret `a2p-att-<alias>` of the namespace `a2p-ns-<namespace>`. The data of the service stays |

The plans of this table, `small` and `medium`, are those of a2p itself, and so are the numbers of this page that depend on a plan. The operator can
[offer others](../how-to/offer-a-plan.md). `GET /kinds` lists the plans that this agent can have, in `values` of the parameter `plan`, and its `description` says what they are. Where a
Capacity is made is not in any answer, and a request that names a place is `invalid_parameters`.

**A `cache` has no password and no network restriction.** Every pod of the cluster can read and
write it: keep no secret in it. It is reachable inside the cluster only, keeps nothing on disk,
and evicts the least recently used keys when it is full. A change of its memory empties it and
interrupts it for some seconds.

Argo CD applies every kind but `namespace` from GitLab's `main`, which it reads every 30 seconds. Until it
has read a merge, the phase is `provisioning`, or `releasing` for a release, with the reason
`awaiting_execution`.

After `released`, GitLab keeps a group, renamed, until the date of its own removal; the name can be
requested again at once.

### Services

The kinds `redis`, `postgresql`, `mysql`, `rabbitmq` and `kafka` are services: their `attachable` is `true`. The `connection` of an
inspected one is its address, such as `{"host": "redis.a2p-redis-orders.svc", "port": 6379}`. Only the users of its
[attachments](#attachment) can log in. What is said here holds for each of them:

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
{"secret": {"namespace": "a2p-ns-team-a", "name": "a2p-att-cache", "keys": ["host", "port", "username", "password", "url", "rotation"]}}
```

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
and not its id: any merged change of that Capacity writes the id. One alias in one namespace is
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

## Phases

The server observes every Capacity by itself, in GitLab and in the live resources: every 5 seconds after a change,
then less and less often, up to once a minute. An answer is the last observation, and `observed_at` says when it began. Reading more often than that
shows nothing new.

The server learns of a merge within about 5 seconds. From then on the phase is `provisioning` or `releasing`, until an observation has seen more: `ready` with
`change.state` `merged` means the merged parameters.

When GitLab does not answer, the last observation stays. After 3 minutes the phase is `unknown` with the reason `observation_stale`, and each condition is
`Unknown`, with its last status in the message; the parameters and the resources stay as last seen. When Kubernetes does not answer, the phase is `unknown`
with the reason `kubernetes_unavailable`.

What the server cannot read itself, it knows from the last job that looked. `observed_at` is then the time of that look. Once it is older than the
[placement](cli.md#placements) allows, the phase is `unknown` with the reason `evidence_stale`. No kind of today is concerned: the resources of each are read live.

| Phase | Means |
|---|---|
| `requested` | The merge request of the creation is open |
| `rejected` | It was closed without being merged |
| `provisioning` | Merged, not applied yet: `awaiting_execution` or `executing` |
| `reconciling` | Applied, and the provider has not reported success yet |
| `ready` | Every resource was read, matches `main` and works |
| `degraded` | Every resource matches, and the provider reports an error |
| `drifted` | Applied, then changed or deleted outside git. Not repaired by the server |
| `failed` | Execution failed or canceled. `partially_applied`: some resources match. `release_failed`: some are left |
| `releasing` | The removal is merged, and something is left or not executed |
| `released` | The removal was executed and nothing is left. `place_taken`: another Capacity has the name since, and nobody looked at what is left |
| `unknown` | A system did not answer, the execution is not known, the last observation is too old (`observation_stale`), what a job saw is too old (`evidence_stale`), or there is none yet (`not_observed`) |

`failed` is not final: the phase follows the evidence when the owner runs the job again. A change or
a release that is not merged leaves the phase as it is: see `change`.

Three conditions carry the evidence, each with its `source`: `Accepted` (the file is on `main`),
`Applied` (`main` was executed) and `Available` (the resources work). `resources` lists each one as
`matching`, `different`, `absent` or `unknown`. `change` is the latest merge request: its state,
its `plan` (`none`, `running`, `passed` or `failed`) and, while it is open, its `mergeability`
(`mergeable`, `needs_rebase`, `conflict`, `checking` or `blocked`).

## Outcomes

A request that was understood and cannot be satisfied is answered with **200**, as UCP asks:
`ucp.status` is `error`, and `messages` says why. Test that field, not the HTTP status alone.

| Code | Means |
|---|---|
| `invalid_parameters` | A field is unknown, missing, of another type, out of range or not a value that the kind lists, or a change would change a parameter that is `immutable`, or an attachment names what is not a merged Capacity of the agent, or an alias that another of its attachments has in the namespace. `path` names it |
| `limit_exceeded` | Above this agent's limit, or a value that its policy does not list. The content states the limit or the allowed values |
| `change_in_progress` | The Capacity has an open merge request |
| `too_many_changes` | The agent has too many open merge requests |
| `no_change` | The parameters are already those of `main` |
| `in_use` | In `2026-12-25`. A release of a Capacity that living attachments of the agent name as their service or their namespace. The content has their ids: release them first. It rests on the registry alone, so it lasts until a server has observed the end of the attachment. To an agent whose profile declares `2026-12-24` only, the answer is 403 `forbidden`, whose content says why and names no attachment |
| `name_unavailable` | In use, or its resources or its removal are not finished |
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
| 403 | `forbidden`: the kind is not in the policy or not in the negotiated version, the profile is another agent's, or the refusal has no code in the negotiated version |
| 404, 405 | `not_found`, `method_not_allowed` |
| 409 | `idempotency_key_reused` |
| 413, 415 | `body_too_large` (64 KiB), `unsupported_media_type` |
| 422 | `profile_malformed`, `version_unsupported` |
| 424 | `profile_unreachable` |
| 500 | `internal_error` |
| 502 | `upstream_refused`: GitLab refuses the server. The owner must act |
| 503 | `upstream_unavailable`; `outcome_unknown`: the write may have happened. Repeat with the same key |

## What of UCP is verified

UCP `2026-08-25`, REST only. Capacity is not commerce, so the server declares no `dev.ucp.*`
capability, no payment handler and no signature.

Passing these tests is not a certification.

| Rule | Verified by |
|---|---|
| The profile and every kind of answer are valid against the official JSON schemas of the tag `v2026-08-25` and the published ones of the negotiated version | `scripts/ucp_test.sh`, with the answers of the tests `TestSamples`, once per version |
| The files of `2026-12-24` are those that were released | `TestFormerVersionUntouched` in `internal/ucp` |
| The latest common version is negotiated, and a former one hides what came later | `TestNegotiate` in `internal/ucp`; `TestNegotiatedVersion`, `TestLaterKindHidden`, `TestRefusalTheVersionCannotName` in `internal/server` |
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
