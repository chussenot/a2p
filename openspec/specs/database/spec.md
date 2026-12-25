# database Specification

## Purpose

The store in which a2p keeps identities, policies, requests and history: whose it is, how it is reached, and how it is changed, saved and restored without losing a record.

## Requirements

### Requirement: A database of a2p's own
a2p SHALL keep its records in PostgreSQL 15 or later, in a database that nothing else uses. It SHALL NOT use GitLab's. The database SHALL be reached only through its connection string, wherever it runs. It SHALL NOT be an authority for what is on `main`, in Kubernetes or in GitLab.

#### Scenario: Managed service
- **WHEN** the connection string names a PostgreSQL outside the cluster, with the two roles
- **THEN** every command works as with the local one

### Requirement: Connection from a secret file
The connection string SHALL be read from a file that the configuration or an option names, again for each new connection. It SHALL state `sslmode`, as `verify-full` or `disable`. No output, log or error SHALL contain the string or its password.

#### Scenario: Silent fallback refused
- **WHEN** the string has no `sslmode`, or `prefer`
- **THEN** the command exits with 1 and says what is accepted

#### Scenario: Wrong password
- **WHEN** the password is wrong
- **THEN** the error names the host, the database and the role, and not the password

#### Scenario: Password replaced
- **WHEN** the password is changed in PostgreSQL and in the file
- **THEN** the next connection of a running process uses the new one

### Requirement: Least privilege
The server SHALL connect with a role that owns no table and cannot delete, truncate or change a definition. Each administrator SHALL have a login role of its own, which PostgreSQL authenticates and whose name a2p records.

#### Scenario: Server's role tries to delete
- **WHEN** a `DELETE`, `TRUNCATE`, `DROP` or `ALTER` is sent with the server's role on any table of a2p
- **THEN** PostgreSQL refuses

#### Scenario: Reserved name
- **WHEN** an administrator named `a2p_server` is asked for
- **THEN** the command exits with 1 and no right changed

### Requirement: Versioned migrations
`a2p database migrate` SHALL apply the migrations of the binary in order, each once and each whole, and record its version, checksum, time and administrator. Two runs at once SHALL give the result of one. Nothing that the role of the server holds open SHALL keep it from its end. A migration SHALL NOT remove or rewrite a record of a Capacity, a request or an event.

#### Scenario: Interrupted
- **WHEN** the process is killed during a migration and run again
- **THEN** the schema is the one an uninterrupted run gives

#### Scenario: Two at once
- **WHEN** two processes migrate an empty database at the same time
- **THEN** both exit with 0 and each migration was applied once

#### Scenario: Changed file
- **WHEN** a migration that was applied differs from the one in the binary
- **THEN** the command exits with 1, names it, and changes nothing

#### Scenario: Records kept
- **WHEN** a database with records, at any earlier version, is migrated
- **THEN** every record is still there and unchanged

#### Scenario: Held up by the server's role
- **WHEN** a session of the server's role keeps the lock of the migrations, or has read a table that a migration changes, and stays open
- **THEN** its connection is ended after a second, and the migration is applied

### Requirement: Schema and program agree
A program SHALL refuse to work on a schema older than its own, naming both versions and the command to run. It SHALL work on the schema of the next release. `a2p database status` SHALL show the version, whether a migration is missing, and the number of records of each table.

#### Scenario: Server newer than the schema
- **WHEN** a command that needs the schema runs before the migration
- **THEN** it exits with 1 and names `a2p database migrate`

#### Scenario: Previous program on a new schema
- **WHEN** the schema has the migrations of the next release
- **THEN** the program works

### Requirement: Local database from the repository
Argo CD SHALL install the local database from GitLab. Neither Argo CD, GitLab nor their start SHALL need it. Its secrets SHALL be made by the setup and never be in git. No act of Argo CD SHALL remove the volume.

#### Scenario: Empty cluster
- **WHEN** `scripts/platform.sh up` and `scripts/database.sh setup` run on an empty cluster
- **THEN** the database answers with the current schema, and running the setup again changes no record

#### Scenario: Application removed
- **WHEN** the Application `a2p-database` is deleted and installed again
- **THEN** every record is still there

#### Scenario: Pod replaced
- **WHEN** the database's pod is deleted
- **THEN** a new one starts with every record

### Requirement: Backup and restore
One command SHALL write a consistent copy while servers work, and one SHALL restore it. A restore SHALL replace the database only once it is complete, keep the former one, and be refused while a server is connected. Removing the platform SHALL first make a backup.

#### Scenario: Restore
- **WHEN** a backup is restored
- **THEN** each table has the records it had at the time of the backup, each role has the rights of a new database, and a later migration works

#### Scenario: Interrupted restore
- **WHEN** a restore is killed at any point and run again
- **THEN** there was a database `a2p` at every moment, and the second run ends with 0

#### Scenario: Damaged file
- **WHEN** the file is cut off
- **THEN** the command exits with 1 and the database in use is unchanged

#### Scenario: Administrator's credential lost
- **WHEN** the owner of the cluster runs `scripts/database.sh admin <name>`
- **THEN** that administrator has a new password and the same name in the history
