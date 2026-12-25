---
title: "ADR-0010: a2p keeps its records in PostgreSQL"
description: Why the server gets a database, why PostgreSQL and not SQLite, where it runs, who connects with which role, and how the schema changes.
audience: contributors
---

# ADR-0010: a2p keeps its records in PostgreSQL

Status: Accepted

## Context

Agents, policies, ownership, idempotency and history must outlive the server and be shared by several.
[ADR-0007](0007-git-only-writes.md) used GitLab as the memory. It cannot refuse a second request in a transaction, hold a
credential, or promise to keep a merge request, and it limits searches.

| | PostgreSQL | SQLite |
|---|---|---|
| Several servers | yes | one machine, one writer; a network file system breaks its locks |
| Work shared between servers | `FOR UPDATE SKIP LOCKED` | by hand |
| Rights | roles per table and verb, enforced outside the program | whoever opens the file can do all |
| Who is the administrator | a login that PostgreSQL authenticates | a user of the machine |
| Backup | `pg_dump` while it runs; every cloud offers it managed | copy of a file, also while it runs |
| To operate | a process, 256 MiB, a password | nothing |

SQLite wins on the last line only, and that line matters for a tool one person runs. The purpose here is several agents, several
servers and a history that the server itself cannot rewrite.

## Decision

- **PostgreSQL 15 or later**, for a2p alone, reached through a connection string in a file. In kind, a StatefulSet that Argo CD
  installs; elsewhere, a managed one. GitLab's own database is not touched.
- **Two roles.** The server's cannot delete, truncate, or change an agent, a policy or an event. Administrators have a login each and
  own the tables through `a2p_admin`.
- **Migrations in the binary**, numbered, each in a transaction, applied by `a2p database migrate` and never by the
  server at its start: the server has no right to, and a restart should not change a schema. They only add; the previous binary
  works on the new schema. There is no way down but the backup.
- **pgx** (`github.com/jackc/pgx/v5`), the first dependency of the module. The standard library has no driver, and writing one is no
  option. pgx brings the pool, cancellation and PostgreSQL's types. SQL is written by hand.

## Alternatives not kept

- **SQLite with a volume.** See above. Moving later would mean new locking, new rights and a data migration.
- **`lib/pq`.** No dependency of its own, but no pool, and fewer types.
- **A migration library or an ORM.** A hundred lines replace the first; the second hides the indexes and locks the design rests on.
- **Encrypting with the default `sslmode`.** `prefer` falls back to plain text in silence. The file must say `verify-full` or `disable`.

## Consequences

- The server is no longer stateless: without its database it answers 503. It has no second, weaker memory to fall back to.
- A backup becomes a duty. `scripts/platform.sh down` makes one before it removes the local database.
- Tests need PostgreSQL. `mise run test` starts one in Docker, on a laptop and in CI.
- In kind the connection is not encrypted. It stays on the machine, as does the GitLab token of the same server.
