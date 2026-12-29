# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. Sections 1 and 6 need an AWS account; the others do not.

## 1. Prepare an account (a2p-45r.1)

- [ ] 1.1 `terraform/bootstrap/aws`, applied by its administrator in the account for tests; GitLab's and the cluster's issuers reachable by AWS, or their documents published
- [ ] 1.2 Try, and write down in the design: a trust policy that tests `sub` and `aud` of GitLab's token, with a job of a fork; which data source finds a bucket and a role by name, with account and tag; that `aws:ResourceAccount` is there when a bucket is *made*, and otherwise the statement for that without it; what a live session can do after its role was deleted
- Files: `terraform/bootstrap/aws/`, `docs/how-to/`
- Requirements: cloud-placement: A placement is prepared by its administrator; Least privilege is a boundary; Execution identities are short-lived and separate
- Depends on: run-terraform-per-capacity 3, human aws-account
- Proof: `terraform -chdir=terraform/bootstrap/aws plan -detailed-exitcode`

## 2. The two kinds (a2p-45r.2)

- [x] 2.1 `object-storage` and `access` in the domain: parameters, references, `in_use`, one grant per workload, the placement of a grant, a namespace that a grant names; both in the catalog
- [x] 2.2 Shared with attachments, not copied: the code of references and use
- Files: `internal/capacity/`, `internal/server/write.go`, `internal/store/request.go`
- Requirements: capacity-object-storage: Parameters of an object storage; What object storage promises; capacity-access: Parameters of an access; An access is made where its service is; A grant does not follow a namespace to another agent; capacity-lifecycle: Identity of a Capacity; catalog-access: Later connections in the catalog
- Depends on: add-engine-neutral-capability 2, add-engine-neutral-capability 3, add-offerings-and-placements 3
- Proof: `mise run test`

## 3. Root modules for AWS (a2p-45r.3)

- [x] 3.1 `object-storage` and `access`, with settings, tags and boundary; validated, tested with a mocked provider, policies as golden files
- [x] 3.2 The provider in the image of the jobs; the backend S3; the check of the owners of references, and the refusal to remove a service in use, in `a2p-terraform`
- Files: `terraform/modules/aws/`, `cmd/a2p-terraform/`, the image of the jobs
- Requirements: capacity-object-storage: What object storage promises; Evidence for a ready object storage; A release loses no object; A storage never has the data of a former one; capacity-access: The engine checks the owner of a grant; A workload uses its own identity; An access is no more than its role; The end of an access; cloud-placement: Resources tell where they come from
- Depends on: run-terraform-per-capacity 2
- Proof: `mise run check`

## 4. The module terraform-aws (a2p-45r.4)

- [x] 4.1 Offerings, settings, connections, evidence of a cloud, which is dated only, and the owner of the namespace of a grant, live; conformance
- [x] 4.2 No library of a cloud in a2p, by the test of imports
- Files: `internal/runplane/terraform/`, `cmd/a2p/modules.go`
- Requirements: capacity-object-storage: Connection of an object storage; Evidence for a ready object storage; capacity-access: A grant does not follow a namespace to another agent; agent-access: a2p has no identity in a cloud
- Depends on: 2, run-terraform-per-capacity 4
- Proof: `mise run check`

## 5. Jobs with a role (a2p-45r.5)

- [x] 5.1 Identity tokens in the pipeline, with the `sub` that `scripts/gitlab.sh` sets, one role per placement and command, the names of sessions
- Files: `templates/a2p-terraform.yml`, `platform/gitlab-groups/`, `docs/how-to/`
- Requirements: cloud-placement: Execution identities are short-lived and separate; Resources tell where they come from
- Depends on: 3
- Proof: `mise run check`

## 6. Proof on AWS (a2p-45r.6)

- [ ] 6.1 The scenario `aws`: the nine points of the design's acceptance and its table of security, each with the refusal of the cloud
- [ ] 6.2 Its evidence, with dates and without numbers of accounts, in the notes of this bead
- Files: `scripts/e2e.py`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: all; agent-access: a2p has no identity in a cloud
- Depends on: 1, 4, 5
- Proof: `scripts/e2e.sh aws`

## 7. Documentation, review and archive (a2p-45r.7)

- [x] 7.1 `docs-curator`: both kinds, how a pod uses an access, how to prepare an account, what to do with a full bucket
- [ ] 7.2 A review of security by a fresh reviewer: every role, trust and policy against what the specification allows; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: all; capacity-lifecycle: all; agent-access: all; catalog-access: all
- Depends on: 6
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
