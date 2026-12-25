# database Specification

## MODIFIED Requirements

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
