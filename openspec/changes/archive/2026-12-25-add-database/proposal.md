# Proposal

## Why

The server keeps nothing. Agents live in a configuration file, a request lives in the description of
a merge request, an audit line in a log nobody keeps. To say who asked for what, months later and from
several servers, a2p needs a store of its own that survives all of them. This change brings that store
and the way to operate it, before anything depends on it.

## What Changes

- PostgreSQL, owned by a2p: a connection, two roles, versioned migrations inside the binary.
- `a2p database migrate` and `a2p database status`.
- For the kind cluster: `platform/a2p-database/`, installed by Argo CD, and `scripts/database.sh`
  with `setup`, `admin`, `backup` and `restore`.
- The first dependency of the Go module: `github.com/jackc/pgx/v5`.

## Capabilities

### New Capabilities

- `database`: what the store promises, how it is reached, changed, saved and restored.

## Scope

In: connection, roles, migrations, the local deployment, backup, restore, tests on a real PostgreSQL.

Out: the tables of agents and requests (the next changes); high availability, replication and
point-in-time recovery, which a managed PostgreSQL gives; scheduled backups; `serve` using the database.

## Dependencies

`serve-gitops-from-gitlab`, for the local database that Argo CD installs from GitLab; the code needs nothing. `add-agent-registry` needs it.

## Impact

- Code: `internal/store`, `cmd/a2p`, `go.mod`. Tests that need PostgreSQL run in `mise run test`, which
  starts one in Docker, on a laptop and in CI alike: no workflow changes.
- Platform: one Application, one image of 450 MB in the node, 256 MiB of memory, 512 at most.
- Decision: [ADR-0010](../../../docs/explanation/decisions/0010-postgresql.md).
