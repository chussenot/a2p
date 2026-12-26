# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. The kind postgresql (a2p-edw.1)

- [ ] 1.1 The kind, its plans, its file, its `connection`, its observation and the text of its release
- [ ] 1.2 Tests of rendering, reading and of each scenario that needs no cluster
- Proof: `mise run test`

## 2. The chart (a2p-edw.2)

- [ ] 2.1 The image on the node, pinned; the chart `platform/postgresql`; the Application `a2p-postgresql`; the admission policy for `a2p-pg-*`; `a2p-postgresql` among the requested parents of `scripts/platform.sh`, `scripts/gitlab.sh` and `scripts/platform_test.sh`
- [ ] 2.2 Tests in `scripts/platform_test.sh`: pinned image, no privilege, the settings of each plan
- Proof: `mise run check`

## 3. Attachment to a postgresql (a2p-edw.3)

- [ ] 3.1 The commands for `postgresql` in the chart `attachment`: make or alter, verify, drop and close; no password in an argument or an output
- [ ] 3.2 The kind is attachable; the keys of its Secret in `connection`
- Proof: `mise run check`

## 4. Proof on the cluster (a2p-edw.4)

- [ ] 4.1 The scenario `postgresql` of `scripts/e2e.py`, in `scripts/e2e.sh all`, with the search for the passwords, the logs of the jobs and of the service included
- [ ] 4.2 In that scenario: a command of the job that the service refuses shows no password; another port of the pod is refused from a pod of the cluster; a role with grants and a role that left its group are released; the pod is deleted, and its successor serves the delivered credential and the data; the chart's file of commands for the kind is run by the test as the job runs it: a command that has a password is made to fail (the creation of a user that exists), and neither its output nor the log of the service has the password; the commands that end a user are run for one that was never made and for one already dropped, and succeed; a credential that the service refuses is delivered again; the pod is deleted after a release, and the user is still gone; a role that left its group and owns a table is released
- Proof: `scripts/e2e.sh postgresql`, then `scripts/e2e.sh all` with more checks than before and none removed

## 5. Documentation (a2p-edw.5)

- [ ] 5.1 Reference of the kind; the how-to names it, with the manifest of a pod that uses it
- [ ] 5.2 `docs-curator`
- Proof: `mise run check-docs && mise run docs-build`

## 6. Review and archive (a2p-edw.6)

- [ ] 6.1 A fresh reviewer reads the merged diff for credentials, authorization and compatibility; every finding is corrected or written as a limit
- [ ] 6.2 The specifications are synchronized and the change is archived
- Proof: `openspec validate --all --strict`
