# capacity-mysql Specification

## ADDED Requirements

### Requirement: Parameters of a mysql
The kind `mysql` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`. `small` SHALL be 512 MiB of memory and 2048 MiB of storage, `medium` 1536 MiB and 8192 MiB. The description of the parameter SHALL state the numbers, and that no plan has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `mysql` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: Settings of a plan of a mysql
A quarter of the memory SHALL be the InnoDB buffer pool, and the connections SHALL be limited to 30 for `small` and 100 for `medium`.

#### Scenario: Settings of the plan
- **WHEN** a `mysql` of the plan `small` is `ready`
- **THEN** `innodb_buffer_pool_size` is 134217728 and `max_connections` is 30

### Requirement: File of a mysql
The desired state SHALL be `platform/a2p-mysql/<name>.json`, one Argo CD Application named `a2p-mysql-<name>` that installs the chart `platform/mysql` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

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

### Requirement: Attachment to a mysql
An attachment that names a `mysql` SHALL deliver an account named like the attachment, for every host, with all privileges on `app` and none elsewhere. A `mysql` limits the name of its attachments to 32 characters, the limit of MySQL for an account: a longer one SHALL have the outcome `invalid_parameters` with the path `$.name`, as `capacity-attachment` allows a kind to do. Its Secret SHALL have the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

#### Scenario: Used from the agent's namespace
- **WHEN** an attachment to a `mysql` is `ready`, and a pod of the agent's namespace takes the Secret as its environment
- **THEN** it creates a table in `app`, inserts a row and reads it

#### Scenario: Name of 33 characters
- **WHEN** an agent requests an attachment to a `mysql` whose namespace and alias give a name of 33 characters
- **THEN** the outcome is `invalid_parameters` with the path `$.name`, and its message states 32

#### Scenario: Limits of the user
- **WHEN** the user of an attachment runs `CREATE USER`, or reads the database `mysql`
- **THEN** it is refused

#### Scenario: Rotation
- **WHEN** the rotation of the attachment changes and it is `ready` again
- **THEN** a login with the former password is refused, one with the new password works, and the data is there

#### Scenario: Form of the url
- **WHEN** the Secret of an attachment to a `mysql` is read
- **THEN** its `url` is `mysql://<username>:<password>@<host>:3306/app`

### Requirement: The password of a mysql is not shown
The statement that has the password SHALL reach the `mysql` client on standard input, never as an argument.

#### Scenario: Failure with the password
- **WHEN** the statement that sets a password fails
- **THEN** the log of MySQL and the log of the job have no password

### Requirement: End of an attachment to a mysql
The release of an attachment to a `mysql` SHALL run a job that drops the account and ends its sessions. The tables stay.

#### Scenario: Released
- **WHEN** the attachment is `released`
- **THEN** a login with its last password is refused, the service has no connection of that user after a minute, and the data is there

### Requirement: Evidence for a ready mysql
A `mysql` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, its health is `Healthy`, and its namespace is active. The rules of execution of a cache SHALL apply, with `a2p-mysql` as the Application that delivers.

#### Scenario: Not accepting connections yet
- **WHEN** the Application is as desired and the pod does not answer on its port yet
- **THEN** the phase is `reconciling`, not `ready`

### Requirement: End of a release of a mysql
A `mysql` SHALL be `released` when both its Application and its namespace are gone. Its database, its volume and its accounts are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Released
- **WHEN** a `mysql` is `released`
- **THEN** the cluster has no volume claim and no volume that was its own

#### Scenario: In use
- **WHEN** the owner releases a `mysql` that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written
