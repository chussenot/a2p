# capacity-attachment Specification

## ADDED Requirements

### Requirement: Parameters of an attachment
The kind `attachment` SHALL belong to the version `2026-12-25` of the capability and have four required parameters: `service`, the id of a Capacity of an attachable kind; `namespace`, the name of a Capacity of the kind `namespace`; `alias`, a string that matches `^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`; and `rotation`, a whole number from 1 to 1000000. `service`, `namespace` and `alias` SHALL be immutable. The name of an attachment SHALL be `<namespace>-<alias>`.

#### Scenario: Name that is not the namespace and the alias
- **WHEN** an agent requests the attachment `orders` with the namespace `team-a` and the alias `cache`
- **THEN** the outcome is `invalid_parameters` with the path `$.name`, and its message gives `team-a-cache`

#### Scenario: Kind that cannot be attached
- **WHEN** the parameter `service` is `cache.orders`, `namespace.team-a` or not an id
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`

#### Scenario: Same alias twice
- **WHEN** an agent requests a second attachment with the namespace and the alias of one it has
- **THEN** the outcome is that of a name in use, and the Secret of the first is not touched

### Requirement: An attachment joins Capacities of one agent
An attachment SHALL be accepted only when the service and the namespace it names are Capacities of the calling agent whose files are on `main` and for which no release is open or merged. Otherwise the outcome SHALL be `invalid_parameters` at the parameter, with the same message whether the Capacity does not exist or belongs to another agent. The check SHALL hold against a release that arrives at the same time.

#### Scenario: Service of another agent
- **WHEN** an agent names a `redis` that another agent owns
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`, the message does not say that the service exists, and nothing is written

#### Scenario: Namespace of another agent
- **WHEN** an agent names its own `redis` and a namespace that another agent owns
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.namespace` and nothing is written

#### Scenario: Service not merged yet
- **WHEN** the creation of the service is still an open merge request
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.service`

#### Scenario: Release at the same time
- **WHEN** the release of a service and an attachment to it are sent together
- **THEN** one of them is accepted and the other is refused

### Requirement: File of an attachment
The desired state SHALL be `platform/a2p-attachments/<name>.json`, one Argo CD Application named `a2p-att-<name>` that installs the chart `platform/attachment` of the repository, with the name, the owner, the kind and the name of the service, the namespace, the alias and the rotation as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed. The file SHALL contain no credential.

#### Scenario: Beside the platform's Applications
- **WHEN** an attachment is requested, rotated and released
- **THEN** no Application but `a2p-attachments` and its own changes, and the Application of the service does not change

### Requirement: The credential is made in the cluster
After each synchronization of an attachment, a job in the namespace of the service SHALL do nothing when the Secret has the rotation of the file, and otherwise SHALL make a random password of at least 32 bytes, create or alter the user named like the attachment inside the service's pod, verify that the user can log in, and only then write the Secret `a2p-att-<alias>` in the namespace `a2p-ns-<namespace>`.

#### Scenario: Delivered
- **WHEN** an attachment to a `redis` is `ready`
- **THEN** the Secret has the keys `host`, `port`, `username`, `password`, `url` and `rotation`, and a pod of the agent's namespace that takes them as its environment can write and read a key

#### Scenario: What the job may do
- **WHEN** the ServiceAccount of the job is used outside its task
- **THEN** in the agent's namespace it can read and change that one Secret and nothing else, and it can read no other Secret of the cluster

#### Scenario: What the user may do
- **WHEN** the delivered user is used
- **THEN** it reads and writes the data of that service, cannot administer it, and is refused by every other service

### Requirement: The password is nowhere else
Between the job and the service, the password SHALL travel on standard input only. It SHALL NOT be in an argument of a command, an environment variable of a pod specification, an annotation, a log or the output of the job.

#### Scenario: Nothing kept beside the Secret
- **WHEN** the Secret of a `ready` attachment is read with all its annotations
- **THEN** the password is in the key `password` and in `url`, and in no annotation

#### Scenario: Command that fails
- **WHEN** the service refuses the command that sets the password
- **THEN** the log of the job says which step failed and has no password

### Requirement: Evidence for a ready attachment
An attachment SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced` and `Healthy`, and the last operation of the Application succeeded for that same source. While that operation runs, the phase SHALL be `reconciling`. When it failed, or a job of it did, the phase SHALL be `degraded` with Argo CD's message.

#### Scenario: Job still running
- **WHEN** Argo CD reports the Application `Synced` and `Healthy` and the job has not ended
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Operation of the former rotation
- **WHEN** the rotation was changed and the last operation that succeeded was for the former one
- **THEN** the phase is `reconciling`

#### Scenario: Service down
- **WHEN** the job cannot reach the service and Argo CD has given up
- **THEN** the phase is `degraded`, and the Secret has the credential of the former rotation, which still works

#### Scenario: Namespace not there yet
- **WHEN** an attachment is merged before the namespace it names exists in the cluster
- **THEN** the phase is not `ready`, and it becomes `ready` once the namespace exists, without another request

### Requirement: The Secret is not read
The server SHALL NOT read the Secret of an attachment: the success of the job, as Argo CD reports it, is the evidence. The documentation SHALL say that `ready` proves the delivery of this rotation, not that the Secret still has it.

#### Scenario: Secret deleted by hand
- **WHEN** someone deletes the Secret of a `ready` attachment
- **THEN** Argo CD makes it again without data, the phase stays `ready`, and the next rotation fills it

#### Scenario: Cost
- **WHEN** an attachment is observed
- **THEN** Kubernetes is read twice, for `a2p-attachments` and for its Application, and no Secret is read

### Requirement: Rotation
A change request with another `rotation` SHALL make a new password for the same user. The former password SHALL work until the new one is in the Secret, and SHALL be refused after. The data of the service SHALL NOT change.

#### Scenario: Rotated
- **WHEN** the rotation of a `ready` attachment goes from 1 to 2 and the attachment is `ready` again
- **THEN** the Secret has the rotation 2 and another password, the former password is refused, and the keys of the service are there

#### Scenario: Same rotation
- **WHEN** the owner sends a change with the rotation the attachment has
- **THEN** the outcome is `no_change`

#### Scenario: Pod that read the Secret at its start
- **WHEN** a rotation is done while a pod runs with the former password in its environment
- **THEN** that pod is refused at its next login, and the documentation says that it must start again

### Requirement: A release ends the credential
An attachment SHALL be `released` only when its Application is gone and the removal was executed. Argo CD SHALL remove the Secret and the Roles, then run a job that drops the user in the service and closes its connections, and SHALL remove the Application only when that job succeeded. The data of the service and the service itself SHALL stay. The merge request of the release SHALL say that the credential stops working and that pods which use it will fail.

#### Scenario: Released
- **WHEN** an attachment is `released`
- **THEN** its Secret, its Roles and its ServiceAccounts are gone, the last password is refused by the service, and the keys of the service are there

#### Scenario: Connection open at the release
- **WHEN** a client holds a connection that it opened with the credential, and the attachment is released
- **THEN** that connection is closed within a minute of the end of the job

#### Scenario: User not dropped yet
- **WHEN** the Secret is gone and the job that drops the user has not succeeded
- **THEN** the phase is `releasing`

#### Scenario: Synchronization still failing
- **WHEN** an attachment whose job fails is released
- **THEN** the phase is `releasing` until Argo CD ends its retries, five at most, and `released` after

### Requirement: What an attachment names cannot be released
A release of a Capacity SHALL be refused with the outcome `in_use` while the registry has a living attachment of the same agent that names it as its service or as its namespace: from the acceptance of the attachment's creation until its end was observed. The message SHALL have the ids of those attachments. An administrator's release SHALL be refused in the same way, as an error of the command.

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

#### Scenario: Client of the former version
- **WHEN** a client that negotiated `2026-12-24` releases a namespace that an attachment names
- **THEN** the answer is 403 `forbidden`, its content says that attachments name it, and nothing is written

#### Scenario: File removed by hand
- **WHEN** someone removes the file of a service from `main` without the server while an attachment names it
- **THEN** the attachment cannot be removed by Argo CD and stays `releasing` when it is released, and the documentation gives the operator's command

### Requirement: Use is decided by the registry
Unlike the refusals of `capacity-requests`, `in_use` SHALL rest on the registry alone, without a reading of GitLab: it can last until the next observation, and it SHALL never let a release through while an attachment that names the Capacity is living.

#### Scenario: Attachment released a moment ago
- **WHEN** the release of an attachment was executed and no server has observed it yet
- **THEN** the release of its service is still refused with `in_use`, and is accepted after the next observation
