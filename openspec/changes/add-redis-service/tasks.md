# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Version 2026-12-25 of the capability (a2p-3gl.1)

- [x] 1.1 `docs/ucp/2026-12-25/`: schemas and OpenAPI with `values`, `immutable`, `attachable`, `connection` and `in_use`; `2026-12-24` unchanged, by a test that compares its files with their digests
- [x] 1.2 The profile declares both versions; negotiation takes the latest common one; the envelope names it
- [x] 1.3 A kind has its version; lists and operations hide later kinds from an agent whose profile has a former version, a replay included, and a refusal without a code in that version is 403: the code, with tests of `internal/capacity` and `internal/server` whose test files add a kind of their own to the table, and of `internal/ucp` for the versions, the negotiation and the codes
- [x] 1.4 Samples and schema tests once per version
- Proof: `mise run test`

## 2. Listed values, immutable parameters and plans (a2p-3gl.2)

- [x] 2.1 `values`, `immutable` and `attachable` in the model of a kind; the table of plans; the description made from it
- [x] 2.2 Allowed values in a policy, refused when they cannot be set; in `GET /kinds`; `limit_exceeded`; a change of an immutable parameter is `invalid_parameters`, after the policy: the code, with tests of the model and of the policy on the tests' own kind
- Proof: `mise run test`

## 3. The kind redis (a2p-3gl.3)

- [x] 3.1 Render and read `platform/a2p-redis/<name>.json`; its `connection`; its observation; the text of its release; the five limits in its description; through the server, with `redis`: `values` in `GET /kinds`, a plan that the policy does not allow, a change of `plan`, and an agent whose profile declares `2026-12-24` only while it has a `redis`: lists, operations and a replay hide it
- [x] 3.2 The chart `platform/redis`, the Application `a2p-redis`, the cache's admission policy extended to `a2p-redis-*`; a StatefulSet of one pod, whose name the rights of the jobs use, with a volume claim; probes that open the port; `a2p-redis` among the requested parents of `scripts/platform.sh`, `scripts/gitlab.sh` and `scripts/platform_test.sh`
- [x] 3.3 Tests of the chart in `scripts/platform_test.sh`: pinned image, no privilege; of the start script: the lines of `default` and `a2p_admin` are replaced wherever they are, those of the attachments stay, digests only
- Proof: `mise run check`

## 4. The kind attachment (a2p-3gl.4)

- [ ] 4.1 Render and read `platform/a2p-attachments/<name>.json`; `connection`; the text of its release; a rotation that does not go up, alone and with a changed alias; a policy with values for `rotation`. The kind is not in the table of kinds yet, so that `main` never has an attachment without the checks of section 5: the tests add it
- [x] 4.2 The image `a2p/attach`, the chart `platform/attachment` with the commands for redis and the rights by name, the Application `a2p-attachments`, the two admission policies: of owners, and of an attachment that is being deleted; the `PostDelete` job with a fixed name and its two finalizers in the file; both jobs without retries of their own and with a deadline of 120 seconds; a user that does not exist counts as dropped; `a2p-attachments` among the requested parents of the three scripts, and `down` removes it before a parent of a service and waits three minutes for its children, then takes the finalizers off those that are left, as it does for the root Application, and names them
- [ ] 4.3 Its observation: the six rules of the design in their order, one test per rule and one per row of the table of failures
- Proof: `mise run check`

## 5. References and use (a2p-3gl.5)

- [ ] 5.1 The two files read on `main` before the request is recorded; the checks in the transaction: the two references, and one alias in a namespace; the kind `attachment` enters the table of kinds with them, and a kind that is not attachable is refused as a `service`
- [ ] 5.2 `in_use` for an agent's release and for an administrator's, which takes the agent's lock and exits with 1, in its place among the refusals; 403 for an agent whose profile declares `2026-12-24` only
- [ ] 5.3 Tests with two agents, and with a release and an attachment that compete; a rejected attachment that is reopened after its service ended, and a rejected release of a service that is reopened: both as the specification states
- [ ] 5.4 `a2p registry import` with attachments on `main`: they are recorded, and their service is in use
- Proof: `mise run test`

## 6. Proof on the cluster (a2p-3gl.6)

- [ ] 6.1 The scenario `redis` of `scripts/e2e.py`, the ten steps of the design, in `scripts/e2e.sh all`
- [ ] 6.2 The search for the passwords in GitLab, the database, the answers, the logs, the annotations and the Application, the log of each job followed while it runs; `ACL LIST`, `CONFIG SET`, `SHUTDOWN`, `DEBUG` and `MONITOR` refused to the delivered user, `KEYS` and `FLUSHALL` served; a credential that the service refuses makes the job deliver again at the same rotation, and a service that does not answer makes it fail without altering the user; the pod of the service deleted after a release, and the user still gone; the rights of the job's token; the admission policies with an object of another owner and with a Secret of an attachment that is being deleted; a command of the job that the service refuses, whose log has no password; a release while the service does not answer, made so by the test with `CLIENT PAUSE`, as the administrator, for longer than the deadline of the job: it ends by itself afterwards, and the user is gone
- Proof: `scripts/e2e.sh redis`, then `scripts/e2e.sh all` with more checks than before and none removed

## 7. Documentation (a2p-3gl.7)

- [ ] 7.1 Reference of the API and of the two kinds; that the storage class of this cluster does not enforce the size of a volume; how to use a service from a pod, rotate and release; what an operator does with an attachment that cannot be removed
- [ ] 7.2 `docs-curator`
- Proof: `mise run check-docs && mise run docs-build`

## 8. Review and archive (a2p-3gl.8)

- [ ] 8.1 A fresh reviewer reads the merged diff for credentials, authorization and compatibility; every finding is corrected or written as a limit
- [ ] 8.2 The specifications are synchronized and the change is archived
- Proof: `openspec validate --all --strict`
