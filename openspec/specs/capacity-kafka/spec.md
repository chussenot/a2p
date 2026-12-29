# capacity-kafka Specification

## Purpose

What a `kafka` is: a Kafka of one agent with a plan, in one broker. This specification covers its parameters and plans, what is installed, the rights of the user of an attachment, how long a former credential is still served, what proves that the service is ready, what a release destroys and the stated limits.

## Requirements

### Requirement: Parameters of a kafka
The kind `kafka` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 768 MiB of memory and 2048 MiB of storage, `medium` 2048 MiB and 8192 MiB. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `kafka` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: Settings of a plan of a kafka
Half of the memory SHALL be the heap of the broker. A segment of a log SHALL be 64 MiB, and messages SHALL be kept seven days, Kafka's default, whatever their size: the description of the kind SHALL say so.

#### Scenario: Settings of the plan
- **WHEN** a `kafka` of the plan `small` is `ready`
- **THEN** the broker runs with a heap of 384 MB

### Requirement: File of a kafka
For the plans of the code, the desired state SHALL be `platform/a2p-kafka/<name>.json`, one Argo CD Application named `a2p-kafka-<name>` that installs the chart `platform/kafka` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `kafka` is requested and released
- **THEN** no Application but `a2p-kafka` and its own changes

### Requirement: Resources of a kafka
The chart SHALL install the namespace `a2p-kafka-<name>`, with the owner's annotation, and one Kafka broker that is also its own controller, with a volume of the plan's storage, and a Service `kafka` on port 9092. Topics SHALL NOT be created by a first message, and every topic has one copy, because there is one broker. It SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Pod started again
- **WHEN** the pod of a `kafka` is deleted and its successor is working
- **THEN** its data is there, and a credential that an attachment delivered before still works

### Requirement: A kafka needs a credential
A `kafka` SHALL serve only users that an attachment delivered. Its only administrator SHALL be the tools of Kafka inside the pod, on a listener that is bound to `localhost`, like every listener but that of the Service, the controller's included; the listener of the Service SHALL accept `SCRAM-SHA-512` only, and a user without a rule SHALL be allowed nothing.

#### Scenario: No credential
- **WHEN** a pod of the cluster produces to a topic without a credential, or with a user that was never delivered
- **THEN** it is refused

#### Scenario: Other ports
- **WHEN** a pod of the cluster connects to another port of the pod of a `kafka` than that of its Service
- **THEN** the connection is refused

### Requirement: Stated limits of a kafka
The description of the kind and the documentation SHALL say that every pod of the cluster can reach the port, that a2p does not encrypt the connection, that the password is the only protection, and that the service is one pod with one volume and no backup.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `kafka` lists the kinds
- **THEN** the description says these four things

### Requirement: Memory and storage of a kafka
The memory of the plan SHALL be the limit of the pod, and its storage the size asked of the cluster for the volume. Nothing else bounds the data, and the cluster's storage class decides whether the size is enforced: the description of the kind SHALL say that a full volume stops the service until an operator acts and that a pod which does not start shows `reconciling`, and the documentation that the class of this repository's cluster does not enforce it.

#### Scenario: Limit of the pod
- **WHEN** a `kafka` of the plan `small` is `ready`
- **THEN** the claim of its volume asks for the storage of the plan, and its pod has a memory limit of 768 MiB

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `kafka` lists the kinds
- **THEN** the description says what a full volume does

### Requirement: Attachment to a kafka
An attachment that names a `kafka` SHALL deliver the SCRAM user `att_<name>` of the attachment, allowed every operation on every topic, group and transactional id of that broker, and none on the cluster itself. Its Secret SHALL have the keys `host`, `port`, `bootstrap`, `username`, `password`, `mechanism`, `protocol` and `rotation`.

#### Scenario: Used from the agent's namespace
- **WHEN** an attachment to a `kafka` is `ready`, and a pod of the agent's namespace takes the Secret as its environment
- **THEN** it creates a topic, produces a message and consumes it

#### Scenario: Limits of the user
- **WHEN** the user of an attachment changes the configuration of the broker or the credential of another user
- **THEN** it is refused

#### Scenario: Rotation
- **WHEN** the rotation of the attachment changes and it is `ready` again
- **THEN** a login with the former password is refused, one with the new password works, and the data is there

#### Scenario: No url
- **WHEN** the Secret of an attachment to a `kafka` is read
- **THEN** it has no key `url`: `bootstrap` is `<host>:9092`, `mechanism` is `SCRAM-SHA-512` and `protocol` is `SASL_PLAINTEXT`

### Requirement: The password of a kafka is not shown
The password SHALL reach the pod, and the tool of Kafka that reads it, on standard input, as `capacity-attachment` says of every kind, and be written to no file. The output of that tool SHALL be discarded: on a refusal, it prints the password.

#### Scenario: Failure with the password
- **WHEN** the tool that sets a password fails
- **THEN** the log of the job says that the step failed and has no password

### Requirement: End of an attachment to a kafka
The release of an attachment to a `kafka` SHALL run a job that deletes the rules of the user, then its credential: from the end of the job, a connection that is open SHALL be refused every topic and group. The topics and their messages stay.

#### Scenario: Released
- **WHEN** the attachment is `released`
- **THEN** a login with its last password is refused, the service has no connection of that user after a minute, and the data is there

### Requirement: Connections of a former credential
Kafka closes no connection on demand, so neither a rotation nor a release does. The broker SHALL serve a connection for 30 seconds at most after its last authentication, and SHALL close one that asks nothing for 30 seconds: a connection that was opened with a former password is served for 30 seconds at most after the password was replaced, and none is left after a minute. The documentation SHALL state these limits, and that a client authenticates again by itself or connects again.

#### Scenario: Connection open at the rotation
- **WHEN** a client goes on asking on a connection that it opened with the former password, and the password was replaced 30 seconds ago
- **THEN** the connection is closed at its next request

#### Scenario: Connection that asks nothing
- **WHEN** a client opened a connection with the former password and asks nothing more
- **THEN** the connection is closed within a minute of the replacement or of the release

#### Scenario: Login that began before the rotation
- **WHEN** a client began a login with the former password before the replacement and ends it later
- **THEN** it is served for 30 seconds at most, once, and the documentation says so

#### Scenario: Client with the current password
- **WHEN** a producer and a consumer work for longer than 30 seconds, and another producer sends one message every 45 seconds
- **THEN** no message fails and no consumer leaves its group

### Requirement: Evidence for a ready kafka
A `kafka` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`: the observation is that of a cache. The rules of execution of a cache SHALL apply, with `a2p-kafka` as the Application that delivers.

#### Scenario: Pod that does not start
- **WHEN** the pod of a `kafka` does not start, or stops, and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling` with the message of a cache that is being installed, for as long as it lasts, unlike a cache; a start or a release ends it

#### Scenario: Not accepting connections yet
- **WHEN** the Application is as desired and the pod does not answer on its port yet
- **THEN** the phase is `reconciling`, not `ready`

### Requirement: End of a release of a kafka
A `kafka` SHALL be `released` when both its Application and its namespace are gone. Its topics, its messages, its volume and its users are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Released
- **WHEN** a `kafka` is `released`
- **THEN** its Application and its namespace are gone, the claim of its volume with the namespace, and within a minute the cluster has no volume that was its own

#### Scenario: In use
- **WHEN** the owner releases a `kafka` that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written
