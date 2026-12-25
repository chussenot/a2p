# Design

The model and the path of a credential are decided in ADR-0014, with what the spike observed. The versions are decided in ADR-0016. This
document gives what an implementer needs beyond them.

## Version 2026-12-25

`internal/ucp` has a list of versions, oldest first. The profile declares each as an entry of the capability, with the schema and spec of
its own directory. Negotiation takes the latest version that the platform's profile also declares, and every later step of the request
knows it. Samples and schema tests run once per version.

Each kind has the version that introduced it: `namespace`, `gitlab-group` and `cache` have `2026-12-24`; `redis` and `attachment` have
`2026-12-25`. Before anything else, an operation that names a kind, in a body or in an id, treats a kind later than the negotiated version
as a kind that does not exist. The lists leave such kinds and Capacities out.

Added by `2026-12-25`, and absent from every answer of `2026-12-24`:

| Where | Member | Meaning |
|---|---|---|
| a parameter of a kind | `values` | the strings the calling agent may use, when the parameter has listed values |
| a parameter of a kind | `immutable` | `true` when a change request cannot change it |
| a kind | `attachable` | `true` when an `attachment` can name a Capacity of this kind |
| a Capacity | `connection` | references only: `host` and `port` for a service, `secret` with `namespace`, `name` and `keys` for an attachment |
| outcomes | `in_use` | `recoverable`; its message has the ids of the attachments |

`connection` is computed from the kind, the name and the parameters, without reading anything. It is present whatever the phase, and it
says where the service or the Secret is once the Capacity is `ready`.

## Plans

A plan is a row of a table in `internal/capacity`: for `redis`, `small` is 64 MiB of memory and 512 MiB of storage, `medium` is 256 MiB
and 2048 MiB. The description of the parameter is made from the table. The server writes the name of the plan and its settings into the
values of the Application, and reading a file compares all of them, as for every kind. The settings of a plan that was released never
change: another size is another value. `plan` is immutable, because the volume of a StatefulSet cannot change its size.

A policy can list the values an agent may use: `"redis": {"values": {"plan": ["small"]}}`. Without a list, every value is allowed.
`GET /kinds` shows the values that remain. A value outside the kind's list is `invalid_parameters`; one that the policy does not allow
is `limit_exceeded`, which names the allowed ones.

## The kind redis

Prefix `redis`. File `platform/a2p-redis/<name>.json`: an Application `a2p-redis-<name>` of the chart `platform/redis`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`, the owner as an annotation, and the finalizer. Its parent is the Application
`a2p-redis`, like `a2p-caches`.

The chart installs the namespace `a2p-redis-<name>`, a StatefulSet of one pod with a volume claim, and the Service `redis` on port 6379.
The pod starts with a script that makes the administrator's password, writes it to a file in memory, and rewrites the two first lines of
the users' file on the volume: `default` is off, `a2p-admin` has the new password. The other lines, the users of the attachments,
stay. Redis keeps its data in an append-only file on the volume and refuses writes when the memory of the plan is full: it does not evict.

The observation is that of a cache: the Application and the namespace. The admission policy that keeps a removed cache removed covers the
namespaces `a2p-redis-*` too.

## The kind attachment

Prefix `att`. Parameters, all required: `service`, the id of the Capacity to attach, as `redis.orders`; `namespace`, the name of a
`namespace` Capacity; `alias`, which matches `^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`; `rotation`, a whole number from 1 to 1000000. The three
first are immutable. The name of an attachment is `<namespace>-<alias>`: one alias in one namespace is then one name, and the rules that
keep a name for one agent keep the Secret for one attachment.

File `platform/a2p-attachments/<name>.json`: an Application `a2p-att-<name>` of the chart `platform/attachment`, with the values `name`,
`owner`, `serviceKind`, `service`, `namespace`, `alias` and `rotation`. Its parent is the Application `a2p-attachments`. Its retry limit
is 5: a deletion waits for the retries of a failing synchronization, about four minutes with 5 and seventeen with the 20 of a cache.

What the chart installs, each with the owner's annotation:

| Namespace | Resource | For |
|---|---|---|
| of the agent, `a2p-ns-<namespace>` | Secret `a2p-att-<alias>`, without data, annotated with the rotation | what the pods of the agent read |
| of the agent | Role and RoleBinding `a2p-att-<alias>`: `get` and `patch` on that Secret only | the job writes the credential |
| of the service | ServiceAccount, Role and RoleBinding `a2p-att-<name>`: `get` on pods and `create` on `pods/exec` | the job reaches the service |
| of the service | a `PostSync` job with a generated name, deleted before it is made again and when it succeeded | makes and delivers the credential |
| of the service | a `PostDelete` job with its own ServiceAccount, Role and RoleBinding | drops the user and closes its connections |

The job does nothing when the Secret already has this rotation. Otherwise it makes 32 random bytes into a password, sends the commands of
the service's kind to the pod on standard input, logs in with the new password, and patches the Secret with `host`, `port`, `username`,
`password`, `url` and `rotation`. The user is the attachment's name and can do everything in the service except administer it. The job
prints no output of a command that had the password. The commands of a kind are one file of the chart; a kind without one makes the
chart fail, so a mistake in the server cannot attach to something else.

The image of the jobs is `a2p/attach`, built from `platform/attach-image/` with the pinned `kubectl` and nothing else, and loaded like the
Terraform image.

## Evidence

An attachment has one resource to observe, its Application. It is `ready` when the Application has the desired source and owner, Argo CD
compared that source and reports `Synced` and `Healthy`, and its last operation succeeded for that source. Without the last condition it
would be `ready` while the job runs: the spike saw `Synced` and `Healthy` for the 20 seconds of a slow job. While the operation runs the
phase is `reconciling`; when a hook of an operation for that source failed, or the operation did, it is `degraded` with Argo CD's message.

It is `released` when the Application is gone and the removal was executed. Argo CD removes the Application only after the `PostDelete` job
succeeded, so nothing more is read. The Secret is never read: the server has no right to, and the job's success is the evidence.

An observation costs the reading of `a2p-attachments` and of the Application: two calls to Kubernetes, one fewer than a cache.

## References and use

A reference is checked twice. Before the request is recorded, the server reads the two files on `main`, as it reads the file of a Capacity
that is changed: both must exist and have the agent as owner. In the transaction that records the request, both must be living Capacities
of the agent whose latest request is not a release. A reference that fails either check is `invalid_parameters` at its parameter, with one
message for "does not exist" and "is not yours".

In the same transaction, a release of a service or of a namespace is refused with `in_use` while the registry has a living attachment
of the agent that names it: from the acceptance of its creation until its end was observed. The transaction already locks the agent, so a
release and an attachment cannot cross. An administrator's release takes the same lock and gets the same refusal, as an error of the
command. This refusal rests on the registry alone and can last one observation too long; it cannot let a release through.

A client of `2026-12-24` that releases a namespace with attachments gets 403 `forbidden`: it has no `in_use`.

## Failure

| What happens | What the agent sees | What ends it |
|---|---|---|
| The namespace or the service is not there yet | `degraded`, then `ready` | Argo CD synchronizes again by itself while something is missing |
| The job fails, the service being down | `reconciling`, then `degraded` after the retries; the former credential still works | a new rotation |
| The Secret is deleted or emptied by hand | `ready`, and an empty Secret | a new rotation. The documentation says so |
| The `PostDelete` job fails | `releasing`, with Argo CD's message | the job succeeds on a retry |
| The service's file is removed from GitLab by hand | the attachment stays `releasing` | an operator removes the finalizers; the how-to gives the command |

## Migration

None is needed for the tables. An index on the parameters of attachments is added only if the plan of the `in_use` query asks for one.
The examples of policy and the documentation name the two kinds. An agent gets them when an administrator adds them to its policy.

## Proof

`scripts/e2e.sh redis`, on the cluster, with two agents:

1. A client of `2026-12-25` finds `redis` with its plans and `attachment`; a client of `2026-12-24` finds neither, and all its answers are
   valid against its schemas.
2. A namespace, a `redis` of the plan `small` and an attachment are requested, merged and become `ready`. `CONFIG GET maxmemory`
   answers 67108864.
3. A pod in the agent's namespace, with the Secret as its environment, writes and reads a key. Without a password, and with the password
   of nothing, it is refused.
4. The other agent cannot attach to that redis, nor into that namespace.
5. A rotation: the Secret has another password, the former one is refused, the key is still there.
6. The releases of the redis and of the namespace have the outcome `in_use`.
7. The attachment is released: the Secret is gone, the last password is refused, and the service has no connection of that user. Then the redis: its namespace and its volume are gone.
8. The server's Kubernetes token cannot read the Secret, and the two passwords are in no file of GitLab, no row of the database, no
   answer and no log line of the server.

The test reads the Secret with the administrator's access to the cluster. The server cannot.
