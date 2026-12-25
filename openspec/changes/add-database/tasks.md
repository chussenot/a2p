# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Connection and migrations (a2p-ddp.1)

- [ ] 1.1 `internal/store`: the connection string's rules, the pool that reads the file again, `SET ROLE` for administrators
- [ ] 1.2 The migrator, its table, its lock and its checksums; a first migration that creates that table only
- [ ] 1.3 `a2p database migrate` and `status`; exit codes as the other commands
- [ ] 1.4 `scripts/with-postgres.sh`, used by `mise run test`; one database per test; one test per scenario of connection, privilege, migration and agreement
- Proof: `mise run test`, `mise run lint`, `mise run build`

## 2. The local database, backup and restore (a2p-ddp.2)

- [ ] 2.1 `platform/a2p-database/` and its Application; the namespace and the superuser's Secret in `up`; the image pinned like the others and checked by `scripts/platform_test.sh`
- [ ] 2.2 `scripts/database.sh setup | admin | create | drop | backup | restore`, and the backup in `platform.sh down`
- [ ] 2.3 `scripts/database_test.sh`, against PostgreSQL in Docker: restore, interrupted restore, damaged file, refusal while connected, reserved names, password in no argument; it runs in `mise run test`
- Proof: `scripts/database_test.sh`, `scripts/platform_test.sh`, then on the cluster: `up`, `setup` twice, pod deleted, `backup`, `restore`

## 3. Documentation (a2p-ddp.3)

- [ ] 3.1 `how-to/run-the-database.md`, `reference/cli.md`, `reference/harness.md`
- Proof: `mise run check-docs`, `mise run docs-build`

## Workflow follow-up

- a2p-ddp.4: independent review of the merged change, then `openspec archive`.
