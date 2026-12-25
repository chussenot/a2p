# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Version 2026-12-25 of the capability

- [ ] 1.1 `docs/ucp/2026-12-25/`: schemas and OpenAPI with `values`, `immutable`, `attachable`, `connection` and `in_use`; `2026-12-24` unchanged, by a test that compares its files with their digests
- [ ] 1.2 The profile declares both versions; negotiation takes the latest common one; the envelope names it
- [ ] 1.3 A kind has its version; lists and operations hide later kinds from a client of a former version
- [ ] 1.4 Samples and schema tests once per version; a test with a client of `2026-12-24` while Capacities of later kinds exist
- Proof: `mise run test`

## 2. Listed values, immutable parameters and plans

- [ ] 2.1 `values` and `immutable` in the model of a kind; the table of plans; the description made from it
- [ ] 2.2 Allowed values in a policy, in `GET /kinds`, and `limit_exceeded`; a change of an immutable parameter is `invalid_parameters`
- Proof: `mise run test`

## 3. The kind redis

- [ ] 3.1 Render and read `platform/a2p-redis/<name>.json`; its observation; the text of its release
- [ ] 3.2 The chart `platform/redis`, the Application `a2p-redis`, the admission policy for `a2p-redis-*`
- [ ] 3.3 Tests of the chart in `scripts/platform_test.sh`: pinned image, no privilege, the users' file kept over a restart
- Proof: `mise run check`

## 4. The kind attachment

- [ ] 4.1 Render and read `platform/a2p-attachments/<name>.json`; the name rule; `connection`
- [ ] 4.2 The image `a2p/attach`, the chart `platform/attachment` with the commands for redis, the Application `a2p-attachments`
- [ ] 4.3 Its observation: the operation of the desired source; the table of the design, one test per row
- Proof: `mise run check`

## 5. References and use

- [ ] 5.1 The two files read on `main` before the request is recorded; the two checks in the transaction
- [ ] 5.2 `in_use` for an agent's release and for an administrator's; 403 for a client of `2026-12-24`
- [ ] 5.3 Tests with two agents, and with a release and an attachment that compete
- Proof: `mise run test`

## 6. Proof on the cluster

- [ ] 6.1 The scenario `redis` of `scripts/e2e.py`, the eight steps of the design, in `scripts/e2e.sh all`
- [ ] 6.2 The search for the passwords in GitLab, the database, the answers and the log
- Proof: `scripts/e2e.sh redis`, then `scripts/e2e.sh all` with more checks than before and none removed

## 7. Documentation

- [ ] 7.1 Reference of the API and of the two kinds; how to use a service from a pod, rotate and release; what an operator does with an attachment that cannot be removed
- [ ] 7.2 `docs-curator`
- Proof: `mise run check-docs && mise run docs-build`

## 8. Review and archive

- [ ] 8.1 A fresh reviewer reads the merged diff for credentials, authorization and compatibility; every finding is corrected or written as a limit
- [ ] 8.2 The specifications are synchronized and the change is archived
- Proof: `openspec validate --all --strict`
