# Design

The model and the path of a credential are decided in ADR-0014, with what the spike observed. The versions are decided in ADR-0016. This
document gives what an implementer needs beyond them.

## Version 2026-12-25

`internal/ucp` has a list of versions, oldest first. The profile declares each as an entry of the service and as an entry of the
capability, with the OpenAPI document and the schema of its own directory; the entries of the service have one endpoint. All declare
one `spec`, the reference page, which says what came with each version. Negotiation takes the latest version that the platform's profile also declares, and every later step of the request
knows it. Samples and schema tests run once per version.

Each kind has the version that introduced it: `namespace`, `gitlab-group` and `cache` have `2026-12-24`; `redis` and `attachment` have
`2026-12-25`. Where an unknown kind is refused today, which is after the checks of the request's form, as a missing key, and before a key is looked
up for a replay, an operation that names a kind, in a body or in an id, treats a kind later than the negotiated version as a kind
that does not exist. The lists leave such kinds and Capacities out. The version is that
of the agent's profile as the server last read it, so it follows a change of the profile after the time the profile is cached: an
hour at most, during which two servers can answer one agent in different versions. That is so today for every change of a profile.

Added by `2026-12-25`, and absent from every answer of `2026-12-24`:

| Where | Member | Meaning |
|---|---|---|
| a parameter of a kind | `values` | the strings the calling agent may use, when the parameter has listed values |
| a parameter of a kind | `immutable` | `true` when a change request cannot change it |
| a kind | `attachable` | `true` when an `attachment` can name a Capacity of this kind as its `service` |
| a Capacity | `connection` | references only: `host` and `port` for a service, `secret` with `namespace`, `name` and `keys` for an attachment |
| outcomes | `in_use` | `recoverable`; its message has the ids of the attachments |

`connection` is computed from the kind, the name and the parameters, without reading anything. It is in the Capacity of an inspection,
whatever the phase, and not in the list or in a receipt. It says where the service or the Secret is once the Capacity is `ready`.

## Plans

A plan is a row of a table in `internal/capacity`: for `redis`, `small` is 64 MiB of memory and 512 MiB of storage, `medium` is 256 MiB
and 2048 MiB. The description of the parameter is made from the table. The server writes the name of the plan and its settings into the
values of the Application, and reading a file compares all of them, as for every kind. The settings of a plan that was released never
change: another size is another value. `plan` is immutable, because the claim of a volume does not shrink, and this cluster's storage class cannot make one larger.

A policy can list the values an agent may use: `"redis": {"values": {"plan": ["small"]}}`. Without a list, every value is allowed.
`GET /kinds` shows the values that remain. `minimum` and `maximum` of a string stay its lengths, as today: 5 and 6 for `plan`, 1 and 20
for `alias`, 1 and 40 for `namespace`, 3 and 64 for `service`. A value outside the kind's list is `invalid_parameters`; one that the policy does not allow
is `limit_exceeded`, which names the allowed ones. A policy with an empty list, an unknown value or a list for a parameter that has
none is refused when it is set, like one with an unknown parameter.

The order of the checks of a request does not change, and each new check stands where the like check stands today: a listed value
with the checks of a parameter, an allowed value with the limits of the policy,
immutability where a change is compared with `main`, after the policy. The files of the references are read after the policy and before
the name's availability, once, at the acceptance. In the transaction the order is: `not_found`, `name_unavailable` and
`change_in_progress` as today, then `in_use`, the reference `service`, the reference `namespace`, the alias, and `too_many_changes`,
for which the open requests of every kind count. The alias is checked in the transaction only.

## The kind redis

Prefix `redis`. File `platform/a2p-redis/<name>.json`: an Application `a2p-redis-<name>` of the chart `platform/redis`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`, the owner as an annotation, and the finalizer. Its parent is the Application
`a2p-redis`, like `a2p-caches`.

The chart installs the namespace `a2p-redis-<name>`, a StatefulSet of one pod with a volume claim, and the Service `redis` on port 6379.
Every service is made so, because the pod of a StatefulSet keeps its name, `redis-0`, and the rights of the jobs are by that name: the
spike saw the right hold after the pod was replaced, and refuse another pod of the namespace and a list of pods. A Deployment's pod
has a generated name. The price: Argo CD reports a StatefulSet whose pod does not start as `Progressing`, three minutes of crashes in
the spike, so the phase stays `reconciling` with the message of a cache that is being installed, where a cache becomes `degraded` after its deadline. A start or a
release ends it, and the description of the kind says so. The storage
is the size asked for the claim: this cluster's storage class does not enforce it (a claim of 16 MiB took 64 MiB), which the
documentation says; for a redis the memory of the plan bounds the data all the same.
The memory limit of the pod is that of a cache: the plan's memory, half of it more, and 32 MiB, so 128 MiB for `small`. Its readiness
and liveness probes open the port and say nothing: `default` is off, and a probe that spoke Redis would need a password.

The pod starts with a script that makes the administrator's password, 32 random bytes as an attachment's, writes it to a file in memory, and replaces the lines of `default` and of `a2p_admin`, wherever Redis wrote them, in
the users' file on the volume: `default` is off, `a2p_admin` has the SHA-256 digest of the new password, the form in which Redis keeps
every password there. The other lines, the users of the attachments,
stay. Redis keeps its data in an append-only file on the volume and refuses writes when the memory of the plan is full: it does not evict.

The synchronization policy of the Application is that of a cache: automated, with pruning and repair, so a namespace deleted by hand
is made again, empty. The observation is that of a cache: the Application and the namespace. The admission policy that keeps a removed cache removed covers the
namespaces `a2p-redis-*` too.

## The kind attachment

Prefix `att`. Parameters, all required: `service`, the id of the Capacity to attach, as `redis.orders`; `namespace`, the name of a
`namespace` Capacity; `alias`, which matches `^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`; `rotation`, a whole number from 1 to 1000000. The three
first are immutable. The name is free, like that of every Capacity. One alias in one namespace is one Secret, so a creation is refused
at `$.parameters.alias` while the registry has a living attachment of the calling agent with that namespace and that alias: a check in the transaction that
checks the references, under the lock of the agent, which owns both. An earlier draft made the name `<namespace>-<alias>`: two pairs
could give one name, an agent could take the name that another needed, and the length had to be counted.

File `platform/a2p-attachments/<name>.json`: an Application `a2p-att-<name>` of the chart `platform/attachment`, with the values `name`,
`owner`, `serviceKind`, `service`, `serviceNamespace`, `namespace`, `alias` and `rotation`; `service` is the name alone, as `orders` for
`redis.orders`, and `serviceNamespace` is the namespace of the service as the server names it, `a2p-redis-orders`, so that the chart has
no table of prefixes. The three finalizers are the one for its resources and the two of the job that ends it. Its parent is the Application `a2p-attachments`. Its retry limit
is 5: a deletion waits for the retries of a failing synchronization. Both jobs have `backoffLimit: 0` and a deadline of 120 seconds:
Argo CD makes the attempts, six with the waits of `a2p-caches` between them, 190 seconds in all. So a failing synchronization ends
after about four minutes when the job fails at once, and after sixteen at most; the spike measured seventeen with 20 retries.
The job of a synchronization has the generated name `a2p-att-<name>-`; for a name of more than 27 characters it is
`a2p-att-<its first 18 characters>-<8 digits of its SHA-256>-`, because Argo CD adds 27 characters and Kubernetes refuses a job whose
name has more than 63: seen with a name of 40. Nothing but the chart reads that name. The synchronization policy is that of a cache's Application:
automated, with pruning and repair; the backoff of the retries is that of `a2p-caches`. The file lists three finalizers: the one that
removes the resources, and the two of the `PostDelete` hook. Argo CD adds those two by itself, and `a2p-attachments` then removes them
as a difference from the file: in the spike a child without them in its file was deleted without its job, and one with them ran it.

What the chart installs, each with the owner's annotation:

| Namespace | Resource | For |
|---|---|---|
| of the agent, `a2p-ns-<namespace>` | Secret `a2p-att-<alias>`, without data, annotated with the rotation | what the pods of the agent read |
| of the agent | Role and RoleBinding `a2p-att-<alias>`: `get` and `patch` on that Secret only | the job writes the credential |
| of the service | ServiceAccount, Role and RoleBinding `a2p-att-<name>`: `get` on the service's pod and `create` on its `pods/exec`, by its name | the job reaches the service |
| of the service | a `PostSync` job with a generated name, deleted before it is made again and when it succeeded; a failed one stays with its pod until the next whole synchronization or the release | makes and delivers the credential |
| of the service | a `PostDelete` job `a2p-att-0end-<name>` with its own ServiceAccount, Role and RoleBinding of that name, which no object of another attachment can have, as no name begins with a digit, which have the same two rights and none in the agent's namespace; all four are deleted when the job succeeded | drops the user and closes its connections |

The job does nothing when the key `rotation` of the Secret's data has this rotation, its `username` is `att_<name>`, its password has the form of one that the job makes, and a login with them,
sent on standard input, succeeds through the Service. When the service refuses that credential, the job makes a new password: so a service that was made again
without its users is delivered again at the next whole synchronization. When the login fails for another cause, the service does not
answer or has no connection left, the job fails and alters nothing: a password that the Secret holds and that works is never replaced without a request. A rotation lower than the one on `main` is `invalid_parameters` at
`$.parameters.rotation`, reported with every immutable parameter that the change would change; an equal one alone is `no_change`. So each accepted rotation is a number that the
Secret never had, and delivers a new password. Otherwise it makes 32 random bytes into a password of 64 hexadecimal digits, which needs no escaping in an address, sends the commands of
the service's kind to the pod on standard input, logs in with the new password through the address of the Service, not through a
socket that trusts everyone, from the service's own pod, which has the client that the job's image lacks, and patches the Secret with `host`, `port`, `username`, `password`, `url` and `rotation`; the `url` is
`redis://<username>:<password>@<host>:6379`. A service has one
password for a user, so the former one is refused from the alteration, some seconds before the Secret has the new one. A job that
stops in between is run again at Argo CD's next attempt and makes another password. The user is `att_<name>`: a Capacity name has no underscore, so it is no user of a service's own, as `default`, `postgres`, `guest`
or `root`, and not the administrator `a2p_admin`. In a redis it has `on ~* &* +@all -@admin`: every command but those of the category `@admin`, as `ACL`,
`CONFIG`, `SHUTDOWN` and `MONITOR`; `DEBUG` is refused to everyone by Redis's own setting. The job
prints no output of a command that had the password. The commands of a kind are one file of the chart; a kind without one makes the
chart fail, so a mistake in the server cannot attach to something else.

Every object of the chart has the annotation `a2p.chussenot.github.io/attachment` with the attachment's name. One admission policy of
`platform/a2p/` refuses such an object in a namespace whose owner annotation is not the object's, or is missing. The server checks the
owners when it accepts a request; the policy holds when a file or a merge request is handled without it. The spike saw it refuse a
Secret, a Role and a Job of one agent in the namespace of another and in a namespace without an owner, and a change of the annotation
afterwards; an object without the annotation was not concerned. So the chart of a service gives its namespace the owner's annotation,
as the chart of a cache does, and a namespace Capacity has it already. The policy fails closed, and its message is a fixed text that
names no agent: "this namespace does not belong to the owner of the attachment".

A second policy, made like `a2p-cache-removed`, refuses to create a Secret, a ServiceAccount, a Role or a RoleBinding of an attachment
while its Application is being deleted: Argo CD can begin a repair during a deletion, and would leave them behind. The spike saw the
refusal, and another attachment's object created at the same time. The objects of the `PostDelete` job are made during the deletion:
the policy leaves out what has Argo CD's hook annotation. The spike saw both sides: without that exception the job's ServiceAccount was
refused and the Application stayed with `DeletionError`; with it the job ran, a Secret of the same attachment without the hook
annotation was still refused, and the Application ended. Like the cache's, it lets through when it cannot
be evaluated.

A third policy, `a2p-attachment-ending`, refuses that a synchronization begins on an Application `a2p-att-…` that is being deleted. Argo CD
begins one when it compared the attachment before the deletion and reads the result after; the second policy refuses its objects, but
the deletion waits for its retries, and the job that drops the user after them. Measured with Argo CD's repository server held for two
seconds around the deletion, which gives that order each time: 250 seconds without the policy, 10 to 13 in 8 releases with it.
Argo CD does not record a deletion as an operation, so the policy does not touch it; an operation already begun ends as before.

The `PostDelete` job has a fixed name. With a generated one, Argo CD made a new job at each look while the first failed: 265 in three
minutes. With a fixed one it makes the failed job again, one at a time, every half minute, without end, reports `DeletionError` with
"PostDelete hook(s) failed", and ended the Application 16 seconds after the cause was gone. So a release that fails resumes by itself.
Meanwhile the parent is not held up: its operation for the commit that removed the child succeeded, and it applied the next commit,
which added another child, within 30 seconds. The server judges the execution of each attachment by its own entry in the parent.

The image of the jobs is `a2p/attach`, built from `platform/attach-image/`, the pinned `alpine` image with the pinned `kubectl`: the scripts use its shell, `/dev/urandom` and `od`, and nothing else, and loaded like the
Terraform image.

## Evidence

An attachment has one resource to observe, its Application. Its phase is the first of these that applies:

1. what the rules of a cache give, with the code that a cache has, unless that is `ready`: what Argo CD compared, its errors, the objects
   that Kubernetes refused;
2. `reconciling` while an operation runs, its retries included, with Argo CD's message;
3. `degraded` with the fixed message "Argo CD repaired this attachment without delivering its credential: request another rotation"
   when the last operation synchronized some resources only, whether it succeeded or failed;
4. `degraded` with Argo CD's message when the last operation failed;
5. `ready` when the last operation was for the desired source;
6. `reconciling`.

Without the fifth condition an attachment would be `ready` while the job runs: the spike saw `Synced` and `Healthy` for the 20 seconds
of a slow job. So a job that fails shows as `reconciling` and then `degraded`, and an object that Kubernetes refuses shows as `degraded`
at once, as for a cache. The Secret is not read: `capacity-lifecycle` is changed to say that the operation is the live evidence.

Argo CD repairs a resource with an operation that names the resources it synchronizes, and runs no job in it: the spike saw
`operation.sync.resources` with the one Secret, and an empty Secret after it. That is the third line of the list above. A benign repair, of a
Role someone edited, costs a rotation; a `ready` without a credential would cost more.

It is `released` when the Application is gone and the removal was executed. Argo CD removes the Application only after the `PostDelete` job
succeeded, so nothing more is read. The Secret is never read: the server has no right to, and the job's success is the evidence.

The rules of execution of a cache apply, with `a2p-attachments` as the Application that delivers. An observation costs the reading of
`a2p-attachments` and of the Application: two calls to Kubernetes, one fewer than a cache.

## References and use

A reference is checked twice. Before the request is recorded, the server reads the two files on `main`, as it reads the file of a Capacity
that is changed: both must exist and have the agent's id as owner. A file from before the registry has a name there: it is refused like one
of another agent, until any change of it was merged, which writes the id. In the transaction that records the request, both must be living Capacities
of the agent whose latest request is not a release that is `queued`, `submitted` or `merged`. `service` is checked before `namespace`.
A rotation checks neither: the references cannot change, and what they name cannot be released. A reference that fails either check is `invalid_parameters` at its parameter, with one
message for "does not exist" and "is not yours".

A release counts from its acceptance and in every state after its merge, while the Capacity lives: only one that was rejected, or never
submitted, leaves the Capacity to be named. `in_use` and the alias are read from the first recorded request of each living attachment,
which is its creation, or after an import the change that the registry has; the three parameters are immutable, so it is the same. A
release reads the Capacity's own file first, as every release does: a service whose file was removed by hand is `already_released`.

In the same transaction, a release of a service or of a namespace is refused with `in_use` while the registry has a living attachment
of the agent that names it: from the acceptance of its creation until its end was observed. The transaction already locks the agent, so a
release and an attachment cannot cross. An administrator's release takes the same lock and gets the same refusal, as an error of the
command. These two refusals rest on the registry alone, where the others of `capacity-requests` read GitLab first. They can last too long, until
the next observation or the next reading of the merge requests; they cannot let through a release of what an attachment of the registry
names. After a restore the registry may lack one: the import, which is already required before a server runs, records the attachments
of `main`.

An agent whose profile declares `2026-12-24` only, and that releases a namespace with attachments, gets 403 `forbidden`: that version
has no `in_use`.

## Failure

| What happens | What the agent sees | What ends it |
|---|---|---|
| The namespace or the service is not there yet | `degraded` with the refusal of Kubernetes | they exist before the five retries end; after that, the remedy is a new rotation |
| The job fails, the service being down | `reconciling` with the failure while Argo CD retries, then `degraded`; the former credential is as it was | a new rotation |
| The job stops after it altered the user | `reconciling`, `degraded` after the last attempt; logins fail | Argo CD's next attempt runs the job again, which makes another password; after the last attempt, a new rotation |
| The users of the service were lost, its namespace intact: its volume lost, or a user dropped by hand | `ready` until the next whole synchronization of the attachment, whose job finds the credential refused and delivers again | a new rotation at any time |
| The namespace of the service was deleted by hand and made again | as the Secret deleted by hand: the Role and the ServiceAccount of the job went with it, and Argo CD repairs them | as above |
| A whole synchronization at an unchanged rotation while the service does not answer | `reconciling`, then `degraded`; the delivered password is as it was | the service answers; then a new rotation, or the next synchronization |
| The Secret is deleted by hand | `degraded` where Argo CD made an empty one by a repair; `ready` with a new password where it synchronized everything | a new rotation, where it is `degraded` |
| The data of the Secret is changed by hand | `ready`: the server does not read the Secret | a new rotation, or the next whole synchronization: its job finds no data, or a credential that the service refuses, and delivers a new password. The documentation says so |
| The service or the namespace came to another agent, or the service is gone, as after a rejected request that the owner reopened | `degraded`, with the refusal; nothing is delivered, and a rotation does not help | the release of the attachment; when the service is concerned, the operator's procedure |
| The attachment is released while its synchronization fails, or before it was delivered | `releasing` for the retries, sixteen minutes at most, then as below; a user that does not exist counts as dropped | nothing to do. A repair that Argo CD begins meanwhile is refused by the second admission policy |
| A `ready` attachment is released, and Argo CD begins a repair in the same second | `releasing`, as in any release: the third policy refuses that the repair begins. Without it, seen in 3 releases of 7 on the cluster, the deletion waited 4 to 5 minutes for the retries, and the credential could work until then | nothing to do |
| The `PostDelete` job fails | `releasing`, with the message of a cache that is being removed; Argo CD has the `DeletionError` | Argo CD makes the job again until it succeeds: it ends by itself when the service answers |
| The job can never succeed: the service never works again, is gone, or is another agent's | the attachment stays `releasing`, and what it names `in_use` | the operator's procedure: remove what is left of the Secret and the Roles, drop the user where the service answers, then remove the finalizers of the Application. `released` then proves what the operator did |

## Migration

None is needed for the tables. An index on the parameters of attachments is added only if the plan of the `in_use` query asks for one.
The examples of policy and the documentation name the two kinds. An agent gets them when an administrator adds them to its policy.

## Proof

`scripts/e2e.sh redis`, on the cluster, with two agents:

1. An agent whose profile declares `2026-12-25` finds `redis` with its plans and `attachment`; one whose profile declares `2026-12-24`
   only finds neither, and all its answers are valid against the schemas of that version.
2. A namespace, a `redis` of the plan `small` and an attachment are requested, merged and become `ready`. `CONFIG GET maxmemory`
   answers 67108864.
3. A pod in the agent's namespace, with the Secret as its environment, writes and reads a key. Without a password, and with the password
   of nothing, it is refused.
4. The other agent, whose profile now declares `2026-12-25`, gets a namespace and a redis of its own. It cannot attach to the first
   agent's redis, nor its own redis into the first agent's namespace.
5. A rotation: the Secret has another password, the former one is refused, the key is still there. The pod of the redis is deleted: its
   successor serves the delivered credential and has the key.
6. The releases of the redis and of the namespace have the outcome `in_use`.
7. The Secret is deleted by hand: either Argo CD repairs it alone, and the phase becomes `degraded` until a rotation, or it synchronizes
   everything, and the job delivers a new password. The test accepts both and ends with a credential that works. A Secret with the annotation of the
   attachment and another owner is refused in the agent's namespace.
8. The server's Kubernetes token cannot read the Secret, the token of a job can read no other Secret and run nothing in another pod, the
   delivered user gets `NOPERM` for `ACL LIST`, and the passwords are in no file of GitLab, no row of the database, no answer, no log
   line of the server, of a job, which the test follows while it runs, or of the service, no annotation of the Secret and nothing of the Application.
9. The attachment is released: the Secret, the Roles and the ServiceAccounts are gone, the last password is refused, and the service has
   no connection of that user. The pod of the redis is deleted: the last password is still refused. Then the redis: its namespace and its volume are gone.
10. A second attachment and its redis: the file of the redis is taken off `main` by hand, the attachment is released and stays
    `releasing`, and meanwhile an attachment of the other agent is requested and becomes `ready`. The operator's procedure is followed:
    the attachment is `released`, and the release of the namespace, which was `in_use`, is accepted.

The test reads the Secret with the administrator's access to the cluster. The server cannot.
