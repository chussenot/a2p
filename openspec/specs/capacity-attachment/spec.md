# capacity-attachment Specification

## Purpose

How an agent uses a service from one of its namespaces: an attachment makes a user of the service and delivers its credential into a Secret there. This specification covers what an attachment names, who makes the credential and where it never is, rotation, release, and what an attachment keeps from being released.

## Requirements

### Requirement: Parameters of an attachment
The kind `attachment` SHALL belong to the version `2026-12-25` of the capability and have four required parameters: `service`, the id of a Capacity of an attachable kind; `namespace`, the name of a Capacity of the kind `namespace`; `alias`, a string that matches `^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`; and `rotation`, a whole number from 1 to 1000000. `service`, `namespace` and `alias` SHALL be immutable.

#### Scenario: Kind that cannot be attached
- **WHEN** the parameter `service` is `cache.orders`, `namespace.team-a` or not an id
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`

#### Scenario: Alias that is not allowed
- **WHEN** the alias is `Cache`, empty or of 21 characters
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.alias`

### Requirement: One alias in a namespace
The name of an attachment SHALL follow the rules of every Capacity name; the kind of its service can limit its length, as its specification says. A creation SHALL be refused with `invalid_parameters` at `$.parameters.alias` while the registry has a living attachment of the calling agent with the same namespace and the same alias. The check SHALL be made with that of the references, in the transaction that records the request, so that two requests cannot both pass.

#### Scenario: Same alias twice
- **WHEN** an agent requests a second attachment, under another name, with the namespace and the alias of one it has
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.alias`, and the Secret of the first is not touched

#### Scenario: Same alias in two namespaces
- **WHEN** an agent requests attachments with the alias `cache` into two of its namespaces
- **THEN** both are accepted

#### Scenario: Two at the same time
- **WHEN** two attachments with one namespace and one alias are requested together
- **THEN** one is accepted and the other is refused

### Requirement: User of an attachment
The user of an attachment in its service SHALL be `att_<name>`, a form that no user of the service's own and no other attachment can have. The key `username` of the Secret SHALL have it.

#### Scenario: Name that a service uses itself
- **WHEN** an agent requests the attachment `default` to a `redis`
- **THEN** its user is `att_default`, and the user `default` of the service is as it was

### Requirement: An attachment joins Capacities of one agent
An attachment SHALL be accepted only when the service and the namespace it names are Capacities of the calling agent whose files are on `main`, with the agent's id as their owner, and that have no release that is queued, submitted, merged or later. Otherwise the outcome SHALL be `invalid_parameters` at the parameter, with one message whatever the cause. The files come first, then the registry, `service` before `namespace` in each, and only the first refusal is reported.

#### Scenario: Service of another agent
- **WHEN** an agent names a `redis` that another agent owns
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`, the message does not say that the service exists, and nothing is written

#### Scenario: Namespace of another agent
- **WHEN** an agent names its own `redis` and a namespace that another agent owns
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.namespace` and nothing is written

#### Scenario: File from before the registry
- **WHEN** the file of the namespace on `main` has the agent's name as its owner, not its id
- **THEN** the outcome is the same `invalid_parameters`, and the documentation says that any merged change of the namespace writes the id

#### Scenario: Service not merged yet
- **WHEN** the creation of the service is still an open merge request
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`

#### Scenario: Both references of another agent
- **WHEN** an agent names a service and a namespace that are both another agent's
- **THEN** the outcome has one message, at `$.parameters.service`

#### Scenario: Kind of the service no longer in the policy
- **WHEN** the policy of the agent names `attachment` and no longer names `redis`, and the agent attaches to a `redis` it owns
- **THEN** the attachment is accepted: the policy is asked for the kind of the request

#### Scenario: Release that was rejected
- **WHEN** the latest request of the service is a release whose merge request was closed without being merged
- **THEN** the attachment is accepted

#### Scenario: Release at the same time
- **WHEN** the release of a service and an attachment to it are sent together
- **THEN** one of them is accepted and the other is refused

### Requirement: File of an attachment
The desired state SHALL be `platform/a2p-attachments/<name>.json`, or with a declared offering `capacity/argocd/<placement>/attachment/<name>.json`: one Argo CD Application `a2p-att-<name>` of the chart `platform/attachment`, with name, owner, service, both namespaces, alias and rotation as values, in the second case also both ids, the owner as an annotation, its three finalizers, and the synchronization policy of a cache with at most 5 retries. It SHALL contain no credential.

#### Scenario: Finalizers in the file
- **WHEN** `a2p-attachments` has synchronized an attachment, and the attachment is released
- **THEN** the job that ends it runs: without the finalizers in the file, the parent removes those that Argo CD adds, and the user would stay

#### Scenario: Execution
- **WHEN** the file of an attachment is merged
- **THEN** the Application of its directory, `a2p-attachments` or that of the placement, delivers it, and the rules of execution of a cache apply with that Application

#### Scenario: Beside the platform's Applications
- **WHEN** an attachment is requested, rotated and released
- **THEN** no Application but the one that delivers it and its own changes, and the Application of the service does not change

### Requirement: The credential is made in the cluster
After each complete synchronization of an attachment, a job in the namespace of the service SHALL deliver, unless `The job delivers only when it must` says otherwise: it SHALL make a password, 32 random bytes as 64 hexadecimal digits, create or alter the user `att_<name>` of the attachment inside the service's pod, verify a login through the address of the Service, and then write the Secret `a2p-att-<alias>` in the namespace `a2p-ns-<namespace>`.

#### Scenario: Delivered
- **WHEN** an attachment to a `redis` is `ready`
- **THEN** the Secret has the keys `host`, `port`, `username`, `password`, `url` and `rotation`, the `url` is `redis://<username>:<password>@<host>:6379`, and a pod of the agent's namespace that takes them as its environment can write and read a key

#### Scenario: What the user may do
- **WHEN** the delivered user is used
- **THEN** it reads and writes the data of that service, cannot administer it, and is refused by another service of the same kind

#### Scenario: Job that fails after it altered the user
- **WHEN** the job stops between the alteration of the user and the writing of the Secret
- **THEN** its next run makes another password and delivers that one

### Requirement: The job delivers only when it must
The job SHALL do nothing when the Secret's data has the rotation of the file and a login with its credential succeeds. When that login fails for another cause than the credential, as a service that does not answer or has no connection left, it SHALL fail without altering the user. It SHALL deliver in every other case: another rotation, no data, or a credential that the service refuses.

#### Scenario: Synchronized again at the same rotation
- **WHEN** an attachment that is `ready` is synchronized whole at its rotation, as after a change of the chart
- **THEN** the job changes nothing, and the delivered password works

#### Scenario: Service that does not answer at an unchanged rotation
- **WHEN** an attachment is synchronized whole at its rotation while its service does not answer, or has no connection left
- **THEN** the job fails, the user is not altered, and the delivered password works once the service answers

#### Scenario: Service made again, empty
- **WHEN** the namespace of a service was deleted by hand, Argo CD made the service again without its users, and then synchronizes the attachment whole
- **THEN** the job finds that the login of the Secret fails and delivers a new password: the attachment is not `ready` with a user that does not exist

### Requirement: Rights of the jobs
The ServiceAccount of the job SHALL be allowed, in the namespace of the service, to `get` the service's pod and to `create` its `pods/exec`, by the name of that pod, and, in the agent's namespace, to `get` and `patch` the Secret of the attachment, by its name. The ServiceAccount of the job that ends an attachment SHALL have the first two rights only. Neither SHALL have another right.

#### Scenario: Outside its task
- **WHEN** the token of the job is used to read another Secret, to list Secrets, or to run a command in another pod of the service's namespace
- **THEN** the Kubernetes API answers 403

### Requirement: The password is nowhere else
Between the job and the service, the password SHALL travel on standard input only. It SHALL NOT be in an argument of a command, an environment variable of a pod specification, an annotation, the Application, a log or the output of the job.

#### Scenario: Nothing kept beside the Secret
- **WHEN** the Secret and the Application of an attachment are read with all their annotations and their status, after a rotation
- **THEN** the two passwords are found in the keys `password` and `url` of the Secret only, and only the second one

#### Scenario: Command that fails
- **WHEN** the service refuses the command that sets the password
- **THEN** the log of the job says which step failed and has no password

### Requirement: Objects of an attachment stay with its owner
The cluster SHALL refuse to create or change a Secret, a ServiceAccount, a Role, a RoleBinding or a Job that has the annotation of an attachment in a namespace whose owner annotation is not that of the object, also when the namespace has none, and when the rule cannot be evaluated. The refusal SHALL be a fixed text that names no agent. So an attachment whose service or namespace came to another agent delivers nothing.

#### Scenario: Namespace that came to another agent
- **WHEN** the namespace of an attachment was taken off `main` by hand and another agent has that name now
- **THEN** Kubernetes refuses the Secret and the Role, the phase is `degraded` with the refusal, a rotation does not help, and the other agent's namespace has nothing of the attachment

#### Scenario: Service that came to another agent
- **WHEN** a rejected attachment is reopened and merged after its service was released and another agent has that name
- **THEN** Kubernetes refuses its ServiceAccount, Role and Job in the service's namespace, and no user is made

### Requirement: References are checked at the acceptance only
The references of an attachment SHALL be checked when its request is accepted, and not again. A merge request that was rejected and that the owner of the platform reopens and merges is the owner's act, like a change of `main` by hand: the documentation SHALL say that it can leave an attachment without its service, release a service that an attachment names, or make a second attachment with an alias that another took meanwhile, and that the operator's procedure ends such an attachment.

#### Scenario: Attachment reopened after its service ended
- **WHEN** a rejected attachment is reopened and merged after its service was released, and nobody has that name
- **THEN** the attachment is living and counts for `in_use`, its phase is `degraded`, nothing is delivered, and its release needs the operator

#### Scenario: Release of a service reopened
- **WHEN** the rejected release of a service is reopened and merged after an attachment to it was accepted
- **THEN** the service is removed with its data, the attachment is `degraded`, and its release needs the operator

### Requirement: A removed attachment is not made again
While the Application of an attachment is being deleted, the cluster SHALL refuse to create a Secret, a ServiceAccount, a Role or a RoleBinding of that attachment, except those of the job that ends it, which have Argo CD's hook annotation: Argo CD can begin a repair during a deletion, as `capacity-cache` found. The cluster SHALL also refuse that a synchronization begins on an attachment that is being deleted, so that its deletion waits for no repair.

#### Scenario: Repair that begins as the attachment is released
- **WHEN** Argo CD compared a `ready` attachment just before its deletion, and begins a repair just after
- **THEN** Kubernetes refuses the repair, and the job that drops the user runs as in any other release

#### Scenario: Repair during the deletion
- **WHEN** something creates the Secret of an attachment whose Application is being deleted
- **THEN** Kubernetes refuses it, an object of another attachment is created as usual, and the ServiceAccount and the Role of the job that ends it are created

### Requirement: Phase of an attachment
The phase of an attachment SHALL be the first of these that applies: what the rules of a cache give for its Application, unless that is `ready`; `reconciling` while an operation runs; `degraded` with a fixed message that asks for another rotation when the last operation synchronized some resources only, or was one that runs no job; `degraded` with Argo CD's message when the last operation failed; `ready` when it was for the desired source, of whatever commit its chart was; else `reconciling`.

#### Scenario: Job still running
- **WHEN** Argo CD reports the Application `Synced` and `Healthy` and the job has not ended
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Operation of the former rotation
- **WHEN** the rotation was changed and the last operation that succeeded was for the former one
- **THEN** the phase is `reconciling`

#### Scenario: New commit of the chart that changes nothing
- **WHEN** an attachment gets a new commit of its chart, and Argo CD finds nothing to change
- **THEN** no operation begins, the credential is the one that was delivered, and the phase is `ready`

#### Scenario: No operation yet
- **WHEN** the Application has no recorded operation
- **THEN** the phase is `reconciling`

#### Scenario: Service down
- **WHEN** the job cannot reach the service
- **THEN** the phase is `reconciling` with the failure while Argo CD retries, `degraded` once it gave up, and the credential of the former rotation is as it was

#### Scenario: Object that Kubernetes refuses
- **WHEN** Kubernetes refuses an object of the attachment, as when its namespace does not exist yet
- **THEN** the phase is `degraded` with the refusal, as for a cache, also while Argo CD retries; it is `ready` by itself if the cause ends before the retries do, and after that the remedy is another rotation

### Requirement: A repair is not a delivery
An operation that synchronized some resources only, as Argo CD makes to repair one, runs no job, nor does a dry run or one with the strategy `apply`: whether it succeeded or failed, the attachment SHALL NOT be `ready` after it, as `Phase of an attachment` says. Another rotation SHALL be the remedy of every `degraded` attachment whose service and namespace are there and its owner's; no reason is added to those of `capacity-lifecycle`.

#### Scenario: Secret deleted by hand
- **WHEN** someone deletes the Secret of a `ready` attachment
- **THEN** Argo CD makes it again without data; where it did so by an operation of some resources only, the phase is `degraded` with the fixed message until another rotation; where it synchronized everything, the job delivered a new password and the phase is `ready`

#### Scenario: Repair after a failure
- **WHEN** the job failed for this source and Argo CD then repaired a resource with success
- **THEN** the phase is `degraded`, not `ready`

### Requirement: The Secret is not read
The server SHALL NOT read the Secret of an attachment: a complete synchronization that succeeded is the evidence. The documentation SHALL say that `ready` proves the delivery of this rotation, and that the server does not notice a Secret whose data someone changed by hand: a rotation delivers a new password, and so does the job of the next complete synchronization when it finds no data or a credential that the service refuses.

#### Scenario: Cost
- **WHEN** an attachment is observed
- **THEN** Kubernetes is read twice, for `a2p-attachments` and for its Application, and no Secret is read

#### Scenario: Data changed by hand
- **WHEN** someone empties the data of the Secret without deleting it
- **THEN** the phase stays `ready`, and another rotation, or the next complete synchronization, fills the Secret with a new password

### Requirement: Rotation
A change request with another `rotation` SHALL make a new password for the same user. From the alteration of the user, the former password SHALL be refused at a login; the Secret SHALL then have the new one. The data of the service SHALL NOT change. The documentation SHALL say that logins fail for some seconds, and that a pod which read the Secret at its start must start again.

#### Scenario: Rotated
- **WHEN** the rotation of a `ready` attachment goes from 1 to 2 and the attachment is `ready` again
- **THEN** the Secret has the rotation 2 and another password, the former password is refused, and the keys of the service are there

#### Scenario: Same rotation
- **WHEN** the owner sends a change with the rotation the attachment has
- **THEN** the outcome is `no_change`

### Requirement: A rotation ends what the former password opened
The connections opened with the former password SHALL be closed before the attachment is `ready` with the new rotation, or within the bound that the kind states.

#### Scenario: Connection open at the rotation
- **WHEN** a pod holds a connection that it opened with the former password, and the attachment is `ready` with the next rotation
- **THEN** that connection is closed

#### Scenario: Login that began before the rotation
- **WHEN** a client began a login with the former password before the rotation, and ends it after the password was replaced
- **THEN** it has no connection when the attachment is `ready` with the next rotation, or within the bound that the kind states

### Requirement: Jobs in the pod of a service do not add up
Where the tools of a kind take memory in the pod of the service, one job at a time SHALL use them. The others SHALL wait outside of the pod, so that a job which was stopped leaves nothing behind that could give the user another password later.

#### Scenario: Six attachments merged together
- **WHEN** six attachments to one `rabbitmq` or one `kafka` of the plan `small` are applied at the same time
- **THEN** all are delivered, and the service was not killed for its memory

### Requirement: A rotation only goes up
A change of an attachment SHALL have a `rotation` greater than the one on `main`; a lower one SHALL have the outcome `invalid_parameters` with the path `$.parameters.rotation`, reported together with every immutable parameter that the change would change, and an equal one alone is `no_change`. So the rotation that a Secret has is never the one of a later request, and the job of that request always makes a password.

#### Scenario: Back to an earlier number
- **WHEN** an attachment has the rotation 2 on `main`, whose job failed after it altered the user, and the agent requests the rotation 1
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.rotation`, and the rotation 3 delivers a new password

### Requirement: A release ends the credential
An attachment SHALL be `released` only when its Application is gone and the removal was executed. Argo CD SHALL remove the Secret and the Roles, then run a job with a fixed name, which no other attachment can have, that drops the user in the service and closes its connections, again until it succeeds, and SHALL remove the Application only then. The data of the service SHALL stay.

#### Scenario: Released
- **WHEN** Argo CD ended an attachment and it is `released`
- **THEN** its Secret, its Roles and its ServiceAccounts are gone, the last password is refused by the service, and the keys of the service are there

#### Scenario: Reviewer reads the release
- **WHEN** the merge request of the release of an attachment is read
- **THEN** it says that the credential stops working and that pods which use it will fail

#### Scenario: Connection open at the release
- **WHEN** a client holds a connection that it opened with the credential, and the attachment is released
- **THEN** that connection is closed within a minute of the end of the job

#### Scenario: Service down at the release
- **WHEN** the Secret is gone and the job that drops the user fails because the service does not answer
- **THEN** the phase is `releasing` with the message of a cache that is being removed, Argo CD's own message stays in Argo CD, and the attachment is `released` by itself once the service answers

#### Scenario: Synchronization still failing
- **WHEN** an attachment is released while a synchronization of it goes on, as one whose job fails
- **THEN** the phase is `releasing` while Argo CD ends its retries, sixteen minutes at most, and until the job that drops the user succeeded

### Requirement: A dropped user stays dropped
A user that does not exist SHALL count as dropped. The job SHALL succeed only once the service has kept the removal where it keeps its users, also when the user did not exist, so that a restart of the service does not bring the user back.

#### Scenario: Service restarted after the release
- **WHEN** the pod of the service is deleted after an attachment to it was released
- **THEN** the last password of that attachment is still refused

#### Scenario: Released before it was delivered
- **WHEN** an attachment whose job never succeeded, so that its user was never made, is released
- **THEN** the job that ends it succeeds, and the attachment is `released`

### Requirement: An attachment that Argo CD cannot end
When the job that ends an attachment can never succeed, because its service does not work again, is gone or belongs to another agent, the attachment SHALL stay `releasing` and what it names SHALL stay in use, until an operator ends it. The documented procedure SHALL remove what is left of the Secret and the Roles, drop the user where the service answers, and only then remove the finalizers of the Application: `released` then proves what the operator did.

#### Scenario: Service that never works again
- **WHEN** the job that drops the user cannot succeed
- **THEN** the attachment stays `releasing`, its service stays in use, and the documentation gives the operator's procedure

#### Scenario: Service of another agent, or gone
- **WHEN** an attachment whose service came to another agent, or is no longer on `main`, is released
- **THEN** the job that ends it is refused or cannot be made, the attachment stays `releasing`, and nothing is run in the other agent's service

#### Scenario: Ended by an operator
- **WHEN** the file of a service was taken off `main` by hand, its attachment was released, and an operator followed the procedure
- **THEN** the Secret and the Roles are gone, the attachment is `released`, the namespace that it named can be released, and the documentation says that a user left in a service that returns is dropped by hand

#### Scenario: Others meanwhile
- **WHEN** an attachment stays `releasing`, and another agent requests, rotates or releases an attachment
- **THEN** that one is executed as usual: an attachment that cannot be ended SHALL NOT delay another

### Requirement: What an attachment names cannot be released
In `2026-12-25`, a release of a Capacity SHALL be refused with the outcome `in_use` while the registry has a living attachment of the same agent whose first recorded request names it as its service or as its namespace: from the acceptance of the attachment's creation until its end was observed. The message SHALL have the ids of those attachments. An administrator's release SHALL be refused in the same way, as an error of the command.

#### Scenario: Service in use
- **WHEN** the owner releases a `redis` that one of its attachments names
- **THEN** the outcome is `in_use` with the severity `recoverable`, the message names the attachment, and nothing is written

#### Scenario: Namespace in use
- **WHEN** the owner releases a namespace that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written

#### Scenario: Attachment requested, not merged
- **WHEN** the creation of the attachment is an open merge request
- **THEN** the release of its service is refused with `in_use`

#### Scenario: After the attachment
- **WHEN** the attachment was observed `released`, or its creation was rejected
- **THEN** the release of the service is accepted

#### Scenario: Agent whose profile has the former version
- **WHEN** an agent whose profile declares `2026-12-24` only releases a namespace that an attachment names
- **THEN** the answer is 403 `forbidden`, its content says that attachments name it, the log of the request has the outcome `in_use`, and nothing is written

### Requirement: Order of the refusals of an attachment
The files of the references SHALL be read after the policy and before the name's availability. In the transaction that records a request, the refusals SHALL come in this order: `not_found`, `name_unavailable` and `change_in_progress` as today, then `in_use`, then the references as the registry has them, `service` before `namespace`, then the alias, then `too_many_changes`. The open requests of an agent SHALL count for `too_many_changes` whatever the version of its profile.

#### Scenario: Name and alias both taken
- **WHEN** an agent requests an attachment whose name another agent has and whose alias one of its attachments has
- **THEN** the outcome is `name_unavailable`

#### Scenario: Release of a service in use that has an open change
- **WHEN** a service that an attachment names has an open change, and its owner releases it
- **THEN** the outcome is `change_in_progress`

### Requirement: What an attachment names can be unknown
An attachment that `a2p registry import` recorded without the parameters of any request, because GitLab has lost that of its creation, SHALL count as naming every service and namespace of its agent and as having every alias, until a change of it gives its parameters or it is released.

#### Scenario: Release beside an attachment that names nothing known
- **WHEN** an import recorded such an attachment, and the release of a service of the same agent is requested
- **THEN** the outcome is `in_use` and names the attachment, until a change of it was requested or it is released

### Requirement: Use is decided by the registry
`in_use`, and the refusal of an attachment whose service or namespace has a release, SHALL rest on the registry alone, without a reading of GitLab beyond the Capacity's own file: they can last until the next observation or the next reading of the merge requests, and SHALL never let through a release of what an attachment of the registry names. After a restore, `a2p registry import` SHALL be applied before a server runs, and SHALL record the attachments of `main` like every Capacity.

#### Scenario: Attachment released a moment ago
- **WHEN** the release of an attachment was executed and no server has observed it yet
- **THEN** the release of its service is still refused with `in_use`, and is accepted after the next observation

#### Scenario: After a restore
- **WHEN** a backup older than an attachment is restored and the import is applied
- **THEN** the attachment is in the registry, and the release of its service is refused with `in_use`

#### Scenario: File removed by hand
- **WHEN** someone removes the file of a service from `main` without the server while an attachment names it
- **THEN** the attachment stays `releasing` when it is released, and the documentation gives the operator's procedure

### Requirement: A reference is of the negotiated version
The creation of an attachment SHALL NOT be able to name, as its service, a Capacity of a kind that the negotiated version does not have. The answer SHALL be that to a service of a kind that no version has. An attachment that exists MAY still be changed: its service stays the same, and a credential can always be replaced.

#### Scenario: Service of a later kind
- **WHEN** an agent owns a Capacity of an attachable kind of `2027-01-01`, and its profile declares `2026-12-25` only
- **THEN** an attachment to it has the outcome `invalid_parameters` at `$.parameters.service`, with the message for a service of a kind that does not exist, and nothing is written

#### Scenario: Attachment from before
- **WHEN** this agent made the attachment while its profile declared `2027-01-01`, and asks for a greater rotation in `2026-12-25`
- **THEN** the change is accepted
