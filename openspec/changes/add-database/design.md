# Design

## Connection

One field of the configuration, `database.url_file`: the path of a file with a PostgreSQL connection
string. What pgx reads from it covers the pool and the limits, so a2p adds no option of its own:

```
postgres://a2p_server:SECRET@host:5432/a2p?sslmode=verify-full&sslrootcert=/etc/a2p/ca.crt&pool_max_conns=10
```

- `sslmode` must be written and be `verify-full` or `disable`. The others encrypt without checking who
  answers, or fall back to plain text in silence; they are refused.
- Set by a2p unless the string has them: `connect_timeout=5`, `statement_timeout=5s`, `lock_timeout=5s`,
  `idle_in_transaction_session_timeout=15s`, `application_name=a2p`, `pool_max_conns=10`.
- The file is read again for each new connection, so a new password needs no restart.
- No error or log line repeats the string.

## Roles

| Role | Login | Owns the tables | May |
|---|---|---|---|
| `a2p_admin` | no | yes | everything on a2p's tables |
| one per administrator, member of `a2p_admin` | yes | no | the same, under its own name |
| `a2p_server` | yes | no | what each migration grants, and never `DELETE` or `TRUNCATE` |

An administrator's connection runs `SET ROLE a2p_admin`, so that what it creates has the right owner, while
`session_user` still names the person. The names of the two roles are fixed; migrations use them. The database belongs to `a2p_admin`, without which
it could not create a table; `CONNECT` is taken from `PUBLIC` and given to the two roles. One SQL file, `internal/store/roles.sql`,
has these statements for `setup`, `restore`, the tests and a managed service.

## Migrations

Files `internal/store/migrations/NNNN_name.sql`, embedded in the binary. The table
`schema_migration(version, name, sha256, applied_at, applied_by)` says what was applied.

`a2p database migrate --database FILE`:

1. sets `statement_timeout` and `lock_timeout` to 0 for itself, and takes an advisory lock for the session, so that two runs follow each other;
2. refuses when a version it has was applied with another checksum;
3. applies each missing one in order, each in one transaction with its row in `schema_migration`.

An interruption rolls back the one under way and keeps those before; the next run continues. Statements
that cannot run in a transaction are not allowed.

**Compatibility.** A migration only adds: a table, a nullable column or one with a default, an index. A structure (never a record of history)
that no program uses any more can be removed, by a release after the last one that used it. A program refuses an older schema and works on a newer one, up to
that of the next release; it does not check further, as the order of the upgrade is documented. The order of an upgrade is: back up, migrate, replace the servers one by one.

**Going back.** The binary of the previous release works on the new schema. There are no down migrations: they would be
the only code allowed to destroy history. The way back from a wrong migration is the backup.

## In the kind cluster

`platform/a2p-database/`: a StatefulSet with one PostgreSQL 18, a volume of 2 GiB, a NodePort 30432
for the server on the machine. Argo CD installs it from GitLab like the rest, and neither Argo CD nor GitLab
needs it: no cycle. `up` makes the namespace `a2p-database` and in it the Secret with the superuser's
password before the Application exists; neither is in the Application. The volume's claim comes from the StatefulSet's template, which Argo CD does not own. So
nothing Argo CD removes takes the volume with it; only `down` deletes the namespace, after its backup.

`scripts/database.sh setup` (idempotent) creates the roles and the database through `kubectl exec`, sets the
passwords of its two files, new ones the first time, writes `server.url` and `admin.url` (mode 0600) under `~/.config/a2p/database/`, and migrates. Its administrator is `operator`.
`admin NAME` creates or repairs one administrator and writes `admin-NAME.url`; a name that begins with `a2p_` or `pg_`, or `postgres`, is refused: also the answer to a lost credential, since it only needs
the right to `exec` in the pod. SQL with a password goes through standard input.

`scripts/database.sh create NAME` and `drop NAME` make and remove one more database on the same server, with the same roles and without touching a password; `backup` and `restore` take
`A2P_DATABASE=NAME`, `a2p` when absent. Each end-to-end run uses one of its own, so it neither fills nor restores the one in use. `drop` refuses `a2p`.

The connection is not encrypted there (`sslmode=disable`): it stays on the machine's bridge, like the
GitLab token of the same server. Everywhere else the documentation asks for `verify-full`.

## Backup and restore

`backup FILE`: `pg_dump --format=custom`, one consistent snapshot while servers run, mode 0600, written beside
and renamed at the end so that a cut-off dump never looks whole. `platform.sh down` makes one first in
`~/.local/state/a2p/`, and stops when it cannot, unless `--no-backup` is given.

`restore FILE`: into a new database `<name>_restore`, made like the first one (a leftover of an interrupted restore is dropped), in one transaction. `a2p database migrate` follows on the copy, as the backup can be
older than the binary: should it fail, the database in use is untouched. Then both renames in one
transaction: the former becomes `<name>_before_<time>`, which stays until the administrator drops it, and the new one takes its name. It prints `a2p database status`. The copy is filled as `operator`, not as the superuser: administrators own the tables,
and a restore calls the functions that these name. For the same reason `roles.sql` looks names up in `pg_catalog` only, from its first statement on. Large objects and default privileges are left out: any role can add some, and one of the server's would stop the restore. Refused while a server
is connected. The roles must exist: `setup` first. What happened after the backup is found again from GitLab
(`add-request-registry`).

A backup holds digests of tokens and keys, names and parameters: no usable credential, but private.

With a managed PostgreSQL: the provider's backups, or the same `pg_dump` and `pg_restore`.

## Failure

| Case | Behaviour |
|---|---|
| Unreachable, wrong password, older schema | the command exits with 1 and says which |
| Lost during a command | nothing is committed; exit 1 |
| Migration interrupted | see above |
| Disk full | PostgreSQL refuses writes; reads go on. In kind a volume cannot grow: back up, change the size, `down`, `up`, restore |

## Tests

`scripts/with-postgres.sh COMMAND` starts the same image in Docker, in memory, with the roles, sets
`A2P_TEST_DATABASE_URL`, runs the command and removes the container. `mise run test` uses it. Each Go test gets a
database of its own. Without the variable those tests are skipped and say so; the task always sets it.
`scripts/database_test.sh` runs in the same task.

## Documentation

ADR-0010; `how-to/run-the-database.md` (setup, administrators, migrations, backup, restore, managed service);
`reference/cli.md`; `reference/harness.md` for the new script and pin.
