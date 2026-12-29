---
title: "ADR-0014: Services and attachments are Capacities, and Argo CD makes the credentials"
description: How a2p offers redis, postgresql, mysql, rabbitmq and kafka to agents, and how a credential reaches an agent's namespace without passing through the server or Git.
audience: contributors
---

# ADR-0014: Services and attachments are Capacities, and Argo CD makes the credentials

Status: Accepted. Extended by [ADR-0019](0019-offerings-and-placements.md): an offering is one plan of a kind, and an operator can declare more of them.

## Context

Agents can request a namespace, a GitLab group and a `cache` without a password. They now need data services that they must log in to: redis,
postgresql, mysql, rabbitmq and kafka. A password has to be made, has to reach the pods of the agent, has to be replaceable, and has to stop
working when the agent gives it up.

The server writes nothing but a branch and a merge request in GitLab ([ADR-0007](0007-git-only-writes.md)), reads Kubernetes with `get`
only, and its repository is public. NetworkPolicy has no effect on the cluster, so only authentication protects a service.

## Decision

- **No second model.** An offering is a kind. An instance is a Capacity. A plan is a parameter `plan` with listed values, and the server
  writes the settings of the plan into the file, so that a reviewer reads real numbers. An attachment is a Capacity of the kind
  `attachment`: a service, a `namespace` Capacity and an alias, all of one agent. The registry, the outbox, the observer and the history are
  the existing ones.
- **The provisioning side makes the credentials.** An attachment is one Argo CD Application. It declares, in the agent's namespace, a Secret
  without data, and a Role that allows one ServiceAccount to read and change that Secret only. After each complete synchronization a job of that
  ServiceAccount, in the namespace of the service, makes a password, creates or alters the user inside the service's pod, checks that the
  login works through the Service, and writes host, port, user and password into the Secret.
- **Local administration, no administrator password to keep.** The job reaches the service with `kubectl exec`, and the secret goes on
  standard input. Inside its pod each service trusts the local administrator: a socket for postgresql and mysql, the Erlang cookie for
  rabbitmq, a listener on `localhost` for kafka, and for redis a password that is made at each start and stays in the pod's memory.
- **The server holds references only.** It never reads a Secret and has no right to. Git, the database, the events, the API, the logs and
  Backstage have the name of the Secret and of its keys, and nothing else.
- **A rotation is a change request.** The parameter `rotation` is a whole number that only goes up: the job skips the rotation that the
  Secret already has, when a login with the Secret's credential works, so going back to one would deliver nothing new. It is an annotation of the Secret, so a new one is a
  difference, Argo CD synchronizes, and the job makes a new password. A service has one password for a user: the former one is refused from the
  alteration, some seconds before the Secret has the new one.
- **A release revokes.** Deleting the Application removes the Secret and the Roles, then a `PostDelete` job with a fixed name drops the
  user. Argo CD makes that job again until it succeeds; the Application is gone only then, and only then is the attachment `released`.
- **The operation is the live evidence.** [ADR-0006](0006-capacity-model.md) wants `ready` to rest on what was read from the live
  system. For an attachment that is the Application's last operation, which ran the job; this decision extends ADR-0006 with it.
- **A service in use cannot be released**, and neither can a namespace: the request is refused while an attachment names it.
- **The cluster keeps agents apart, not only the server.** An admission policy refuses an object of an attachment in a namespace whose
  owner annotation is another's or missing, and a second one refuses what a repair would make again while an attachment is deleted. The server checks owners when it accepts a request; the policy holds when a merge request or a file is
  handled without it.
- **Only a complete synchronization proves a delivery.** Argo CD repairs a resource without running the job, so the server calls an
  attachment `ready` only when its last operation synchronized everything, and `degraded` after a repair, until another rotation.
- **One chart per service and one for attachments**, in `platform/`, like `cache`. One small image with `kubectl` runs the jobs.

## What was observed

On the cluster of this repository (Argo CD 3.6.7), with a redis and an attachment from a branch that was deleted afterwards:

| Question | Observed |
|---|---|
| Does the credential reach the other namespace? | Yes, in 11 seconds. A pod there read and wrote with it, and was refused without it. |
| Is the application ready when Argo CD says `Synced` and `Healthy`? | No: both are true while the job still runs. The operation must have succeeded for the same source. |
| Does a rotation leave a gap? | The Secret kept the former password until the job replaced it, but the service refuses it from the alteration: some seconds in which a new login fails. Pods that read the Secret at start must start again. |
| Is the password anywhere else? | With `ignoreDifferences` on the Secret, Argo CD copied its data into the `last-applied-configuration` annotation. Without it, and with a Secret that has no data in Git, the annotation has none, and the data is not a difference. |
| Can the job keep one name? | No. With one name, a second synchronization took the former job for the new one, and the Application could not be deleted. A generated name, deleted before a retry, worked. |
| What if the job fails? | Argo CD retries with the source it started with, and a deletion waits for the retries: 17 minutes with 20 of them. A job that failed for a moment succeeded at the retry. |
| What if the Secret is deleted by hand? | Argo CD puts back an empty one and runs no job: a repair is an operation that names the resources it synchronizes. The next rotation fills it. |
| Does the release revoke? | Yes, in 9 seconds: user, Secret and Roles were gone. |
| Does the release run under a parent Application? | Only when the file lists the two finalizers of the hook: the parent removed those that Argo CD had added, and the child was deleted without its job. |
| Does the policy against a repair during a deletion let the release job through? | Only with an exception for what has Argo CD's hook annotation: without it the job's ServiceAccount was refused and the Application stayed with `DeletionError`; with it the job ran, and a Secret of the same attachment without that annotation was still refused. |
| Do the rights of a job, by the name of the service's pod, hold after the pod was replaced? | Yes for the pod of a StatefulSet, which keeps its name: the job's account ran a command in the new pod, and was refused another pod of the namespace and a list of pods. A Deployment's pod has a generated name. |
| What does Argo CD say of a StatefulSet whose pod does not start? | `Progressing`, for the three minutes of crashes that were watched: the phase stays `reconciling`, where a cache becomes `degraded` after its deadline. |
| Does the cluster enforce the size of a volume? | No: a claim of 16 MiB took 64 MiB. The storage of a plan is what is asked of the storage class, and this cluster's does not enforce it. |
| Does a role of PostgreSQL that holds grants drop? | Not after `REASSIGN OWNED` alone: "privileges for table". With `DROP OWNED` in between it does, and the tables stay with `app_owner`. |
| Does a release that cannot end hold up the others? | No: the parent's operation succeeded, and it applied the next commit, which added another child, within 30 seconds. |
| What if the job of the release fails? | With a fixed name, Argo CD made it again every half minute, reported `DeletionError`, and ended the Application 16 seconds after the cause was gone. With a generated name it made a new job at each look: 265 in three minutes. |
| What if the service is deleted first, by hand? | The attachment cannot be deleted: its job has no namespace. Argo CD reports `DeletionError`. |
| Can the cluster refuse an object of one agent in the namespace of another? | Yes: an admission policy that compares the owner annotations refused a Secret, a Role and a Job of an attachment there and in a namespace without an owner, and a change of the annotation; an object that is not of an attachment was not concerned. |
| Can it refuse what a repair makes again during a deletion? | Yes: a policy like the cache's refused a Secret of an attachment whose Application was being deleted, and let through that of another. |

## Alternatives not kept

- **The server makes the password.** It would hold every credential in memory and need a right to write Secrets. Both are what
  ADR-0007 and the limit on its Kubernetes identity exist to prevent.
- **External Secrets Operator or Vault.** A store of secrets and an operator more to run, and something still has to create the user in
  the service. Worth it when credentials must leave the cluster.
- **An operator per service** (CloudNativePG, Strimzi and others). Each brings its own resources, its own image and 200 MB or more, on a
  machine with 16 GB. A chart gives credentials, readiness and removal for one instance without one. An operator stays the answer where a
  chart cannot: replication, backups, upgrades of a major version.
- **A password in the values of the Application.** It would be in Git, which is public.
- **A Job that Argo CD treats as a resource**, instead of a hook. Its health would be simpler to read, but a Job cannot be changed, so
  each change of the chart would need a new name, and a rotation would leave jobs behind.

## Consequences

- The ServiceAccount of an attachment can run commands in the pod of its service, and in no other pod: it is an administrator of that one
  service. It exists in the namespace of the service, where no agent starts pods.
- Whoever can read Secrets in the agent's namespace has the credential. a2p gives no right there and takes none away.
- `ready` says that the job delivered the credential of this rotation. A Secret that someone deletes is noticed, because Argo CD repairs
  it; data that someone changes is not noticed by the server, which does not read it: a rotation delivers a new
  password, and so does the job of the next whole synchronization when it finds no data or a credential that the service refuses.
- A harmless repair, of a Role that someone edited, also makes an attachment `degraded` until a rotation.
- The connection is not encrypted by a2p, and any pod can reach the port: the password is the only protection. No plan promises backups or
  high availability; a service is one pod and one volume.
- The storage of a plan is what is asked of the cluster's storage class. Where the class does not enforce it, as on the cluster of this
  repository, a service can fill the node's disk, which stops every service: production needs a class that enforces sizes.
- A service is a StatefulSet of one pod, so that the rights of a job can name its pod. A pod that does not start therefore shows
  `reconciling`, not `degraded`, until it starts or the service is released.
- A service whose users were lost by hand, its namespace intact, keeps `ready` attachments until their next whole synchronization, whose job finds the
  credential refused and delivers again; a rotation does it at once.
- A service that never works again, is gone or came to another agent leaves an attachment that only an operator can end, with a
  documented procedure. `released` then proves what the operator did; a user left in a service that returns is dropped by hand.
- Whoever writes `main` by hand is trusted, as the owner of the platform is. A file whose owner is changed there moves a namespace
  with what is in it; the admission policy only keeps new objects of an attachment out of it.
