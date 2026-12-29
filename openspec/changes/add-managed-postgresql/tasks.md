# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. Sections 1 and 4 need both clouds.

## 1. What both services really do (a2p-12r.1)

- [ ] 1.1 On one instance of each: the script of today's attachment as the provider's administrator; what must be different, written into the design
- [ ] 1.2 The host as the design expects it; the policy on the secrets that RDS names itself; the network from the cluster; time to make and to remove
- [ ] 1.3 A release with rows that were written last, and a restore from what it left
- [ ] 1.4 `evidence.md` in this change: for each point the command, the date and what the cloud answered, without numbers of accounts
- Files: `openspec/changes/add-managed-postgresql/{design,evidence}.md`, `terraform/bootstrap/`
- Requirements: capacity-attachment: File of an attachment; Attachment to a service outside the cluster; capacity-postgresql: The address of a managed postgresql; The end of a managed postgresql
- Depends on: add-object-storage-on-aws 6, add-object-storage-on-gcp 4, human managed-database-network
- Proof: `test -s openspec/changes/add-managed-postgresql/evidence.md && openspec validate add-managed-postgresql --strict`

## 2. The root modules (a2p-12r.2)

- [ ] 2.1 RDS and Cloud SQL with the table of the design; health; a release with `prepare` and `forget`; the state searched for secrets
- [ ] 2.2 In `a2p-terraform`: the comparison of the host, the wait for the last backup, the refusal to remove a database in use, the owner of a source; `postgresql_domain` in the placement
- Files: `terraform/modules/{aws,gcp}/postgresql/`, `cmd/a2p-terraform/`, `internal/capacity/placement.go`
- Requirements: capacity-postgresql: A restore stays with its owner; What a managed plan promises; The address of a managed postgresql; A managed postgresql that does not work; No password of an administrator leaves the cloud; The end of a managed postgresql
- Depends on: 1
- Proof: `mise run check`

## 3. Kind and attachment (a2p-12r.3)

- [ ] 3.1 Managed plans in the kind; the refusals; what a release says; the `provisioner` of a kind with two engines, which the former versions and the catalog say (`add-engine-neutral-capability`, design)
- [ ] 3.2 The chart `attachment-managed`, its job with the check of owners, the exception in the admission policy, its identity, the certificate; the module `argocd` for a service of another module
- Files: `internal/capacity/postgresql.go`, `internal/runplane/argocd/`, `platform/attachment-managed/`, `platform/placements/`
- Requirements: capacity-postgresql: Plans in the cluster and managed plans; capacity-attachment: Attachment to a service outside the cluster; A job outside the cluster checks the owner; The credential is made in the cluster; Rights of the jobs; Objects of an attachment stay with its owner
- Depends on: 2, run-crossplane-on-aws 2, operate-control-plane 4
- Proof: `mise run check && scripts/e2e.sh postgresql`

## 4. Proof on both clouds (a2p-12r.4)

- [ ] 4.1 The scenarios `postgresql-aws` and `postgresql-gcp`: the seven points of the design's acceptance on each
- Files: `scripts/e2e.py`
- Requirements: capacity-postgresql: all; capacity-attachment: all
- Depends on: 3
- Proof: `scripts/e2e.sh postgresql-aws postgresql-gcp`

## 5. Documentation, review and archive (a2p-12r.5)

- [ ] 5.1 `docs-curator`: the plans, the restore, what a client must do for TLS
- [ ] 5.2 A fresh reviewer: security and loss of data; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-postgresql: all; capacity-attachment: all
- Depends on: 4
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
