# capacity-rabbitmq Specification

## Purpose

What a `rabbitmq` is: a RabbitMQ of one agent with a plan and one virtual host. This specification covers its parameters and plans, what is installed, the rights of the user of an attachment, how that user ends, what proves that the service is ready, what a release destroys and the stated limits.

## Requirements

### Requirement: Parameters of a rabbitmq
The kind `rabbitmq` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 384 MiB of memory and 1024 MiB of storage, `medium` 1024 MiB and 4096 MiB. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `rabbitmq` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: Settings of a plan of a rabbitmq
RabbitMQ SHALL stop accepting messages when it uses 40 percent of the plan's memory.

#### Scenario: Settings of the plan
- **WHEN** a `rabbitmq` of the plan `small` is `ready`
- **THEN** the memory high watermark is 40 percent of 384 MiB

### Requirement: File of a rabbitmq
For the plans of the code, the desired state SHALL be `platform/a2p-rabbitmq/<name>.json`, one Argo CD Application named `a2p-rmq-<name>` that installs the chart `platform/rabbitmq` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `rabbitmq` is requested and released
- **THEN** no Application but `a2p-rabbitmq` and its own changes

### Requirement: Resources of a rabbitmq
The chart SHALL install the namespace `a2p-rmq-<name>`, with the owner's annotation, and one RabbitMQ with a volume of the plan's storage, the virtual host `/`, and a Service `rabbitmq` on port 5672 for AMQP 0-9-1. The management interface SHALL NOT be enabled. It SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Pod started again
- **WHEN** the pod of a `rabbitmq` is deleted and its successor is working
- **THEN** its data is there, and a credential that an attachment delivered before still works

### Requirement: A rabbitmq needs a credential
A `rabbitmq` SHALL serve only users that an attachment delivered. Its only administrator SHALL be the command `rabbitmqctl` inside the pod, which needs no password there. The Erlang cookie SHALL be made at the first start and kept on the volume only, the ports of Erlang SHALL be bound to `localhost`, and the default user `guest` SHALL NOT exist once the service is ready.

#### Scenario: No credential
- **WHEN** a pod of the cluster opens an AMQP connection as `guest`, or with a user that was never delivered
- **THEN** the connection is refused

#### Scenario: Other ports
- **WHEN** a pod of the cluster connects to another port of the pod of a `rabbitmq` than that of its Service
- **THEN** the connection is refused

### Requirement: Stated limits of a rabbitmq
The description of the kind and the documentation SHALL say that every pod of the cluster can reach the port, that a2p does not encrypt the connection, that the password is the only protection, and that the service is one pod with one volume and no backup.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `rabbitmq` lists the kinds
- **THEN** the description says these four things

### Requirement: Memory and storage of a rabbitmq
The memory of the plan SHALL be the limit of the pod, and its storage the size asked of the cluster for the volume. Nothing else bounds the data, and the cluster's storage class decides whether the size is enforced: the description of the kind SHALL say that a full volume stops the service until an operator acts and that a pod which does not start shows `reconciling`, and the documentation that the class of this repository's cluster does not enforce it.

#### Scenario: Limit of the pod
- **WHEN** a `rabbitmq` of the plan `small` is `ready`
- **THEN** the claim of its volume asks for the storage of the plan, and its pod has a memory limit of 384 MiB

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `rabbitmq` lists the kinds
- **THEN** the description says what a full volume does

### Requirement: Attachment to a rabbitmq
An attachment that names a `rabbitmq` SHALL deliver the user `att_<name>` of the attachment, without tags, that may configure, write and read everything in the virtual host `/`. Its Secret SHALL have the keys `host`, `port`, `username`, `password`, `vhost`, `url` and `rotation`.

#### Scenario: Used from the agent's namespace
- **WHEN** an attachment to a `rabbitmq` is `ready`, and a pod of the agent's namespace takes the Secret as its environment
- **THEN** it declares a queue over AMQP, publishes a message and gets it back

#### Scenario: Limits of the user
- **WHEN** the delivered user is checked with `rabbitmqctl list_users`
- **THEN** it has no tag, so it could administer nothing if the management interface were enabled

#### Scenario: Rotation
- **WHEN** the rotation of the attachment changes and it is `ready` again
- **THEN** a login with the former password is refused, one with the new password works, and the data is there

#### Scenario: Form of the url
- **WHEN** the Secret of an attachment to a `rabbitmq` is read
- **THEN** its `url` is `amqp://<username>:<password>@<host>:5672/%2F`

### Requirement: The password of a rabbitmq is not shown
The password SHALL reach `rabbitmqctl` on standard input, never as an argument.

#### Scenario: Failure with the password
- **WHEN** the command that sets a password fails
- **THEN** the log of RabbitMQ and the log of the job have no password

### Requirement: End of an attachment to a rabbitmq
The release of an attachment to a `rabbitmq` SHALL run a job that deletes the user and then closes its connections, so that none is opened in between. The queues and their messages stay.

#### Scenario: Released
- **WHEN** the attachment is `released`
- **THEN** a login with its last password is refused, the service has no connection of that user after a minute, and the data is there

### Requirement: Evidence for a ready rabbitmq
A `rabbitmq` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`: the observation is that of a cache. The rules of execution of a cache SHALL apply, with `a2p-rabbitmq` as the Application that delivers.

#### Scenario: Pod that does not start
- **WHEN** the pod of a `rabbitmq` does not start, or stops, and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling` with the message of a cache that is being installed, for as long as it lasts, unlike a cache; a start or a release ends it

#### Scenario: Not accepting connections yet
- **WHEN** the Application is as desired and the pod does not answer on its port yet
- **THEN** the phase is `reconciling`, not `ready`

### Requirement: End of a release of a rabbitmq
A `rabbitmq` SHALL be `released` when both its Application and its namespace are gone. Its queues, its messages, its volume and its users are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Released
- **WHEN** a `rabbitmq` is `released`
- **THEN** its Application and its namespace are gone, the claim of its volume with the namespace, and within a minute the cluster has no volume that was its own

#### Scenario: In use
- **WHEN** the owner releases a `rabbitmq` that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written
