# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. History for agents

- [ ] 1.1 Indexes, the two queries with the agent's id, the operation, its schema and OpenAPI path; a sample in `TestSamples`; the existing definitions unchanged
- [ ] 1.2 Tests for each scenario, with two agents and one name
- Proof: `mise run test`

## 2. History and release for administrators

- [ ] 2.1 `a2p capacity list | show | release` and `a2p audit`; the release through the outbox, with its merge request's text
- [ ] 2.2 Tests that run the built command, also with the server's connection string
- Proof: `mise run test`

## 3. Proof of the control plane

- [ ] 3.1 `scripts/e2e.sh attribution` as in the design, with backup and restore
- [ ] 3.2 `scripts/e2e.sh all`, and the search of the logs, the events and the database for every token and key that was used
- [ ] 3.3 A rebuild from an empty cluster with the documented commands only
- Proof: `scripts/e2e.sh all`, exit 0; the commands of `run-platform.md`, `run-the-database.md` and `run-the-server.md`

## 4. Documentation

- [ ] 4.1 The pages of the design, and `README.md`
- Proof: `mise run check-docs`, `mise run docs-build`

## Workflow follow-up

- Independent review of the merged change, then `openspec archive`.
