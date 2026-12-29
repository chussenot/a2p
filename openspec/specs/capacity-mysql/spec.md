# capacity-mysql Specification

## Purpose

What a `mysql` is: a MySQL of one agent with a plan and one database, `app`. This specification covers its parameters and plans, what is installed, the rights of the user of an attachment, how that user ends, what proves that the service is ready, what a release destroys and the stated limits.

## Requirements

### Requirement: Parameters of a mysql
The kind `mysql` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 512 MiB of memory, 2048 MiB of storage and 30 connections; `medium` 1536 MiB, 8192 MiB and 100. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `mysql` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: Settings of a plan of a mysql
A quarter of the memory SHALL be the InnoDB buffer pool, the connections SHALL be limited to those of the plan, and the performance schema SHALL be off.

#### Scenario: Settings of the plan
- **WHEN** a `mysql` of the plan `small` is `ready`
- **THEN** `innodb_buffer_pool_size` is 134217728 and `max_connections` is 30

### Requirement: File of a mysql
For the plans of the code, the desired state SHALL be `platform/a2p-mysql/<name>.json`, one Argo CD Application named `a2p-mysql-<name>` that installs the chart `platform/mysql` of the repository, with the name, the owner, the plan and the three numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `mysql` is requested and released
- **THEN** no Application but `a2p-mysql` and its own changes

### Requirement: Resources of a mysql
The chart SHALL install the namespace `a2p-mysql-<name>`, with the owner's annotation, and one MySQL with a volume of the plan's storage, one database `app`, and a Service `mysql` on port 3306. The pod SHALL be ready only when MySQL answers on its network port, not on the socket of its first start. It SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Pod started again
- **WHEN** the pod of a `mysql` is deleted and its successor is working
- **THEN** its data is there, and a credential that an attachment delivered before still works

### Requirement: A mysql needs a credential
A `mysql` SHALL serve only users that an attachment delivered. Its only administrator SHALL be `root@localhost`, which has no password and can connect from inside the pod only; no account without a password SHALL be reachable from the network, and the pod SHALL listen on port 3306 only.

#### Scenario: No credential
- **WHEN** a pod of the cluster connects as `root`, with or without a password
- **THEN** the connection is refused

#### Scenario: Other ports
- **WHEN** a pod of the cluster connects to another port of the pod of a `mysql` than that of its Service, as 33060
- **THEN** the connection is refused

### Requirement: Stated limits of a mysql
The description of the kind and the documentation SHALL say that every pod of the cluster can reach the port, that a2p does not encrypt the connection, that the password is the only protection, and that the service is one pod with one volume and no backup.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `mysql` lists the kinds
- **THEN** the description says these four things

### Requirement: What an agent must know of a mysql
The description of the kind SHALL also say that the name of an attachment to it has 28 characters at most, that what was defined through an attachment fails after its release until it is made again, and that a client which refuses TLS must ask for the server's public key.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `mysql` lists the kinds
- **THEN** the description says these three things

### Requirement: Memory and storage of a mysql
The memory of the plan SHALL be the limit of the pod, and its storage the size asked of the cluster for the volume. Nothing else bounds the data, and the cluster's storage class decides whether the size is enforced: the description of the kind SHALL say that a full volume stops the service until an operator acts and that a pod which does not start shows `reconciling`, and the documentation that the class of this repository's cluster does not enforce it.

#### Scenario: Limit of the pod
- **WHEN** a `mysql` of the plan `small` is `ready`
- **THEN** the claim of its volume asks for the storage of the plan, and its pod has a memory limit of 512 MiB

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `mysql` lists the kinds
- **THEN** the description says what a full volume does

### Requirement: Attachment to a mysql
An attachment that names a `mysql` SHALL deliver the account `att_<name>` of the attachment, for every host, with all privileges on `app` and none elsewhere. A `mysql` limits the name of its attachments to 28 characters, as MySQL limits an account to 32: a longer one SHALL have the outcome `invalid_parameters` with the path `$.name`, checked with the parameters. Its Secret SHALL have the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

#### Scenario: Used from the agent's namespace
- **WHEN** an attachment to a `mysql` is `ready`, and a pod of the agent's namespace takes the Secret as its environment
- **THEN** it creates a table in `app`, inserts a row and reads it

#### Scenario: Name of 29 characters
- **WHEN** an agent requests an attachment of 29 characters to a `mysql`
- **THEN** the outcome is `invalid_parameters` with the path `$.name`, and its message states 28

#### Scenario: Limits of the user
- **WHEN** the user of an attachment runs `CREATE USER`, or reads the database `mysql`
- **THEN** it is refused

#### Scenario: Rotation
- **WHEN** the rotation of the attachment changes and it is `ready` again
- **THEN** a login with the former password is refused, one with the new password works, and the data is there

#### Scenario: Form of the url
- **WHEN** the Secret of an attachment to a `mysql` is read
- **THEN** its `url` is `mysql://<username>:<password>@<host>:3306/app`

### Requirement: An event of a mysql ends with its account
An event that a user made SHALL NOT be able to change the password of that user, nor keep a rotation or a release from ending. The release SHALL drop the account first, which ends its events, and then close its connections.

#### Scenario: Event that sets a password
- **WHEN** the user of an attachment made an event that runs `SET PASSWORD = 'known'` each second, and the rotation changes
- **THEN** the password of the Secret works, and `known` is refused

#### Scenario: Event that is always running
- **WHEN** an event of the user is running at each moment, and the attachment is rotated, then released
- **THEN** both end, and no event of that user runs any more

### Requirement: The password of a mysql is not shown
The statement that has the password SHALL reach the `mysql` client on standard input, never as an argument.

#### Scenario: Failure with the password
- **WHEN** the statement that sets a password fails
- **THEN** the log of MySQL and the log of the job have no password

### Requirement: End of an attachment to a mysql
The release of an attachment to a `mysql` SHALL run a job that drops the account and ends its sessions. The tables stay. A view, routine, trigger or event made through an attachment keeps that account as its definer and fails once it is dropped, until it is made again.

#### Scenario: Released
- **WHEN** the attachment is `released`
- **THEN** a login with its last password is refused, the service has no connection of that user after a minute, and the data is there

### Requirement: Evidence for a ready mysql
A `mysql` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`: the observation is that of a cache. The rules of execution of a cache SHALL apply, with `a2p-mysql` as the Application that delivers.

#### Scenario: Pod that does not start
- **WHEN** the pod of a `mysql` does not start, or stops, and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling` with the message of a cache that is being installed, for as long as it lasts, unlike a cache; a start or a release ends it

#### Scenario: Not accepting connections yet
- **WHEN** the Application is as desired and the pod does not answer on its port yet
- **THEN** the phase is `reconciling`, not `ready`

### Requirement: End of a release of a mysql
A `mysql` SHALL be `released` when both its Application and its namespace are gone. Its database, its volume and its accounts are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Released
- **WHEN** a `mysql` is `released`
- **THEN** its Application and its namespace are gone, the claim of its volume with the namespace, and within a minute the cluster has no volume that was its own

#### Scenario: In use
- **WHEN** the owner releases a `mysql` that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written
