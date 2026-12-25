# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Tables and store (a2p-sgc.1)

- [ ] 1.1 Migration: `agent`, `credential`, `policy`, `event`, their constraints, the trigger, the grants of `a2p_server`
- [ ] 1.2 `internal/store`: agents, credentials, policies, each act with its event in one transaction; the one query that authenticates
- [ ] 1.3 Tests on PostgreSQL for each scenario of `agent-registry` and `audit-trail` that needs no server, with the search for tokens and the refused statements
- Proof: `mise run test`

## 2. The command line of administrators (a2p-sgc.2)

- [ ] 2.1 `a2p agent` with its subcommands, and `import`; the token alone on standard output; `--json` for `list` and `inspect`
- [ ] 2.2 Tests that run the built command, also with the server's connection string
- Proof: `mise run test`, `mise run build`

## 3. The server reads the registry (a2p-sgc.3)

- [ ] 3.1 `database.url_file` required, `agents` refused; authentication, profile, policy and the state of the agent at each request; `/readyz` with `database`
- [ ] 3.2 Tests for each modified requirement, with the database stopped and started, and with two servers
- [ ] 3.3 `scripts/a2p.sh setup` and `scripts/e2e.py` create their agents through the command line, the latter in a database made for the run and dropped at its end; `scripts/ucp_test.sh` still passes
- Proof: `mise run test`, `scripts/e2e.sh agents` (create, use, limit, suspend, reactivate, rotate, revoke, search for tokens in the database and the logs)

## 4. Documentation (a2p-sgc.4)

- [ ] 4.1 `how-to/manage-agents.md`, configuration reference, `reference/cli.md`, `run-the-server.md`
- Proof: `mise run check-docs`, `mise run docs-build`

## Workflow follow-up

- a2p-sgc.5: independent review of the merged change, then `openspec archive`.
