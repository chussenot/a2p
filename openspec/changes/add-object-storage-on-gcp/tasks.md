# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. Sections 1 and 4 need a GCP project.

## 1. Prepare a project (a2p-m5r.1)

- [ ] 1.1 `terraform/bootstrap/gcp`, applied by its administrator; the public keys of GitLab and of the cluster uploaded
- [ ] 1.2 Try, and write down in the design: the mapping of audience and branch, with a job of a branch, of a fork and a scheduled one refused; what Crossplane does with a bucket of another project; the condition on names, the limit on grants, the impersonation by Crossplane's provider
- Files: `terraform/bootstrap/gcp/`, `docs/how-to/`
- Requirements: cloud-placement: Grants are limited by the cloud
- Depends on: run-terraform-per-capacity 3, human gcp-project
- Proof: `terraform -chdir=terraform/bootstrap/gcp plan -detailed-exitcode`

## 2. Terraform (a2p-m5r.2)

- [x] 2.1 The two root modules, the backend, the provider in the image, the module `terraform-gcp`, the jobs with Google's federation
- Files: `terraform/modules/gcp/`, `internal/runplane/terraform/`, `cmd/a2p-terraform/`, `templates/a2p-terraform.yml`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: Clouds are told apart where they differ
- Depends on: add-object-storage-on-aws 4, add-object-storage-on-aws 5
- Proof: `mise run check`

## 3. Crossplane (a2p-m5r.3)

- [x] 3.1 The two charts, the packages, the placement's namespace and configuration, the module `crossplane-gcp`; the same names as Terraform's
- [x] 3.2 On the local cluster with a project that nobody has: the scenario of `crossplane-aws-offline` for both clouds, and no grant before Google has said whose the bucket is
- Files: `platform/{object-storage-gcp,access-gcp,gcp-provider,placement-gcp}/`, `internal/runplane/crossplane/`, `scripts/{placement.sh,e2e.py,e2e.sh}`, `terraform/bootstrap/gcp/`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: A name proves nothing; cloud-placement: What an engine takes over is stated; cloud-placement: Another role replaces the former one
- Depends on: 2, run-crossplane-on-aws 4
- Proof: `mise run check && scripts/e2e.sh crossplane-gcp-offline`

## 4. Proof on GCP, per engine (a2p-m5r.4)

- [ ] 4.1 The scenario `gcp` with the steps of `aws`; the table of security; the comparison of engines and that of clouds
- Files: `scripts/e2e.py`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: all
- Depends on: 1, 3
- Proof: `scripts/e2e.sh gcp`

## 5. Documentation, review and archive (a2p-m5r.5)

- [x] 5.1 `docs-curator`: how to prepare a project, how a pod uses an access inside and outside GKE, the differences of both clouds
- [ ] 5.2 A review of security by a fresh reviewer; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-object-storage: all; capacity-access: all; cloud-placement: all
- Depends on: 4, add-object-storage-on-aws 7
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`

## 6. Names that Google refuses (a2p-m5r.6)

- [x] 6.1 A kind says what a provider does not take of a request, and the server refuses it before anything is recorded: a storage with Google's name, an identity that is too long

- Files: `internal/capacity/{kind,access}.go`, `internal/server/write.go`, `docs/reference/capacity-api.md`
- Requirements: capacity-access: An identity that the cloud cannot take is refused; capacity-object-storage: A name that the provider refuses
- Depends on: 2
- Proof: `mise run check`
