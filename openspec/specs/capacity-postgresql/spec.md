# capacity-postgresql Specification

## Purpose

What a `postgresql` is: a PostgreSQL of one agent with a plan and one database, `app`. This specification covers its parameters and plans, what is installed, the rights of the user of an attachment, how that user ends, what proves that the service is ready, what a release destroys and the stated limits.

## Requirements

### Requirement: Parameters of a postgresql
The kind `postgresql` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 256 MiB of memory, 1024 MiB of storage and 30 connections; `medium` 1024 MiB, 4096 MiB and 100. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `postgresql` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: Settings of a plan of a postgresql
A quarter of the memory SHALL be the shared buffers, and the connections SHALL be limited to those of the plan, beside the 3 that PostgreSQL keeps for its superuser.

#### Scenario: Settings of the plan
- **WHEN** a `postgresql` of the plan `small` is `ready`
- **THEN** `SHOW shared_buffers` answers 64MB and `SHOW max_connections` answers 33, and a thirty-first connection of the agent is refused

### Requirement: File of a postgresql
For the plans of the code, the desired state SHALL be `platform/a2p-postgresql/<name>.json`, one Argo CD Application named `a2p-pg-<name>` that installs the chart `platform/postgresql` of the repository, with the name, the owner, the plan and the three numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `postgresql` is requested and released
- **THEN** no Application but `a2p-postgresql` and its own changes

### Requirement: Resources of a postgresql
The chart SHALL install the namespace `a2p-pg-<name>`, with the owner's annotation, and one PostgreSQL with a volume of the plan's storage, one database `app`, and a Service `postgresql` on port 5432. It SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Pod started again
- **WHEN** the pod of a `postgresql` is deleted and its successor is working
- **THEN** its data is there, and a credential that an attachment delivered before still works

### Requirement: A postgresql needs a credential
A `postgresql` SHALL serve only users that an attachment delivered. Its only administrator SHALL be the superuser `postgres`, which can connect through the socket inside the pod only: its password is made at the first start and kept nowhere, a connection from the network needs a password with `scram-sha-256`, and the pod listens on port 5432 only.

#### Scenario: No credential
- **WHEN** a pod of the cluster connects to `app` without a password, or as `postgres` with any password
- **THEN** the connection is refused

#### Scenario: Other ports
- **WHEN** a pod of the cluster connects to another port of the pod of a `postgresql` than that of its Service
- **THEN** the connection is refused

### Requirement: Stated limits of a postgresql
The description of the kind and the documentation SHALL say that every pod of the cluster can reach the port, that a2p does not encrypt the connection, that the password is the only protection, and that the service is one pod with one volume and no backup.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `postgresql` lists the kinds
- **THEN** the description says these four things

### Requirement: Memory and storage of a postgresql
The memory of the plan SHALL be the limit of the pod, and its storage the size asked of the cluster for the volume. Nothing else bounds the data, and the cluster's storage class decides whether the size is enforced: the description of the kind SHALL say that a full volume stops the service until an operator acts and that a pod which does not start shows `reconciling`, and the documentation that the class of this repository's cluster does not enforce it.

#### Scenario: Limit of the pod
- **WHEN** a `postgresql` of the plan `small` is `ready`
- **THEN** the claim of its volume asks for the storage of the plan, and its pod has a memory limit of 256 MiB

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `postgresql` lists the kinds
- **THEN** the description says what a full volume does

### Requirement: Attachment to a postgresql
An attachment that names a `postgresql` SHALL deliver the role `att_<name>` of the attachment, a member of `app_owner` whose sessions act as `app_owner`, so that what it creates belongs to the service and stays when the attachment goes. Its Secret SHALL have the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

#### Scenario: Used from the agent's namespace
- **WHEN** an attachment to a `postgresql` is `ready`, and a pod of the agent's namespace takes the Secret as its environment
- **THEN** it creates a table in `app`, inserts a row and reads it

#### Scenario: Name that the service uses itself
- **WHEN** an agent requests the attachment `postgres` to a `postgresql`
- **THEN** its role is `att_postgres`, and the superuser `postgres` is as it was

#### Scenario: Limits of the user
- **WHEN** the user of an attachment runs `CREATE ROLE`, or connects to the database `postgres`
- **THEN** it is refused

#### Scenario: Rotation
- **WHEN** the rotation of the attachment changes and it is `ready` again
- **THEN** a login with the former password is refused, one with the new password works, and the data is there

#### Scenario: Form of the url
- **WHEN** the Secret of an attachment to a `postgresql` is read
- **THEN** its `url` is `postgresql://<username>:<password>@<host>:5432/app`

### Requirement: Rights in a postgresql
The database SHALL belong to the superuser. A role `app_owner` that cannot log in SHALL own its schema `public` and be able to connect to it, to create in it and to use temporary tables. The role `PUBLIC` SHALL have no right on `app`, on `postgres` or on `template1`.

#### Scenario: Schema of an agent
- **WHEN** the user of an attachment creates a schema, a temporary table and the extension `pgcrypto` in `app`
- **THEN** it succeeds, and what it created belongs to `app_owner`

### Requirement: What an agent leaves in a postgresql does not reach its superuser
Nothing that the user of an attachment makes or sets SHALL run as the superuser, or stop a rotation or a release. The user SHALL NOT be able to give settings to the database, and the job SHALL look up names among those of PostgreSQL alone.

#### Scenario: Setting of the database
- **WHEN** the user of an attachment runs `ALTER DATABASE app SET search_path = public`
- **THEN** it is refused

#### Scenario: Function with the name of one that the job calls
- **WHEN** the user of an attachment made in `public` a function `pg_terminate_backend(int, int)` that creates a superuser, and the attachment is rotated, then released
- **THEN** both succeed, and the function was not called

### Requirement: Attachments to a postgresql trust each other
The documentation SHALL say that every attachment to a `postgresql` has the same rights, so that code which one left, as a trigger, runs with the rights of who uses the table and can change its password also after a rotation or a release; and that after a leak the functions and triggers must be looked at, or the service replaced.

#### Scenario: Reader of the documentation after a leak
- **WHEN** an agent reads how to replace a password that somebody may have read
- **THEN** the page says what else to look at

### Requirement: The password of a postgresql is not shown
For the statement that has the password, the job SHALL turn off the logging of statements and of failed statements in its own session.

#### Scenario: Failure with the password
- **WHEN** the statement that sets a password fails
- **THEN** the log of PostgreSQL has no password

### Requirement: End of an attachment to a postgresql
The release of an attachment to a `postgresql` SHALL run a job that forbids the role to log in, ends its sessions, gives what it owns to `app_owner`, revokes what was granted to it, and drops it. What it created stays.

#### Scenario: Released
- **WHEN** the attachment is `released`
- **THEN** a login with its last password is refused, the service has no connection of that user after a minute, and the data is there

#### Scenario: Role that left its group
- **WHEN** a session of the user ran `SET ROLE NONE`, created a table that the role itself owns, and the attachment is released
- **THEN** the table belongs to `app_owner` and the role is dropped

#### Scenario: Role with grants
- **WHEN** a session of the service granted a right on a table to the role of the attachment, and the attachment is released
- **THEN** the grant is gone, the role is dropped and the table stays

### Requirement: Evidence for a ready postgresql
A `postgresql` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`: the observation is that of a cache. The rules of execution of a cache SHALL apply, with `a2p-postgresql` as the Application that delivers.

#### Scenario: Pod that does not start
- **WHEN** the pod of a `postgresql` does not start, or stops, and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling` with the message of a cache that is being installed, for as long as it lasts, unlike a cache; a start or a release ends it

#### Scenario: Not accepting connections yet
- **WHEN** the Application is as desired and the pod does not answer on its port yet
- **THEN** the phase is `reconciling`, not `ready`

### Requirement: End of a release of a postgresql
A `postgresql` SHALL be `released` when both its Application and its namespace are gone. Its database, its volume and its roles are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Released
- **WHEN** a `postgresql` is `released`
- **THEN** its Application and its namespace are gone, the claim of its volume with the namespace, and within a minute the cluster has no volume that was its own

#### Scenario: In use
- **WHEN** the owner releases a `postgresql` that one of its attachments names
- **THEN** the outcome is `in_use` and nothing is written
