# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. Only section 5 needs the AWS account.

## 1. Providers (a2p-5rc.1)

- [x] 1.1 Try, and write down in the design: the memory of the two packages and the definitions on the local machine; that Argo CD's deletion waits for a managed resource, and its `PostDelete` hook too; that a finalizer which the chart states is kept, holds an object that the provider has not read yet, and goes when it has; the moments of the jobs around the ConfigMap, with a resource that never gets healthy and with a missing definition
- [ ] 1.2 The packages with fixed versions, the names of their ServiceAccounts, the activation policy; nothing of it on a platform without such a placement
- Files: `platform/aws-provider/`, `platform/gitlab-provider/activation.yaml`, `scripts/platform.sh`
- Requirements: crossplane-execution: Only what is used is installed
- Depends on: record-executions 4
- Proof: `mise run check`; section 4 runs them

## 2. The charts (a2p-5rc.2)

- [ ] 2.1 `object-storage-aws` and `access-aws`: golden manifests, the settings that stay, the names, settings and policies equal to those of Terraform
- [ ] 2.2 The namespace, the configuration, the ServiceAccount, the RBAC and the `AppProject` of a placement; the jobs that check the owners of a grant and write that a Capacity was made and ended, in a namespace of their own
- Files: `platform/object-storage-aws/`, `platform/access-aws/`, `platform/placement-aws/`, `scripts/placement.sh`, `scripts/placement_test.sh`
- Requirements: crossplane-execution: A Capacity is one Application of managed resources; One namespace, one configuration, one role per placement
- Depends on: 1, add-offerings-and-placements 4, add-object-storage-on-aws 3
- Proof: `mise run check`

## 3. The module crossplane-aws (a2p-5rc.3)

- [ ] 3.1 File, evidence by the design's table, the proof of an end, the account of what was taken over, the event `recreated`; conformance; the owner of the namespace of a grant; a2p's `get` on the managed kinds and on the proofs
- Files: `internal/runplane/crossplane/`, `internal/server/observer.go`, `cmd/a2p/modules.go`
- Requirements: crossplane-execution: The provider's word counts for the present object; What is changed by hand is corrected; A release ends when the cloud has deleted
- Depends on: 2, add-object-storage-on-aws 4
- Proof: `mise run check`

## 4. Without a cloud (a2p-5rc.4)

- [ ] 4.1 On the local cluster with a role that does not exist: `degraded`, a release, the `AppProject`'s refusals, no proof after a rebuilt cluster
- [ ] 4.2 The procedure for a restore of GitLab, and the guard of `scripts/gitlab.sh` for `capacity/`
- Files: `scripts/{e2e.py,gitlab.sh}`, `docs/how-to/`
- Requirements: crossplane-execution: The provider's word counts for the present object; One namespace, one configuration, one role per placement; A release ends when the cloud has deleted; Restoring Git deletes nothing by itself
- Depends on: 3
- Proof: `scripts/e2e.sh crossplane-aws-offline`

## 5. Proof on AWS, per engine (a2p-5rc.5)

- [ ] 5.1 The role in the bootstrap (written, and compared with its files in `terraform/tests/bootstrap/aws/`; not applied); a namespaced `ProviderConfig` with the token of a ServiceAccount of its namespace; that a setting without `Delete` stays on the bucket
- [ ] 5.2 The scenario `aws` for each engine and the comparison; the six points of the design's acceptance
- [ ] 5.3 The table of what differs, from measurements
- Files: `terraform/bootstrap/aws/`, `scripts/e2e.py`, `docs/`
- Requirements: crossplane-execution: all; run-plane: An agent cannot tell the engine
- Depends on: 4, add-object-storage-on-aws 6
- Proof: `scripts/e2e.sh aws`

## 6. Documentation, review and archive (a2p-5rc.6)

- [ ] 6.1 `docs-curator`: how to add a placement for Crossplane, upgrade a provider, take over resources after a loss of the cluster; that `Available` says when a bucket was made again, in the reference of the API with its kinds
- [ ] 6.2 A fresh reviewer looks for a way from a requested file to another role; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: crossplane-execution: all; run-plane: all
- Depends on: 5
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
