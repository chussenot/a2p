# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. The document and its age (a2p-3u7.1)

- [x] 1.1 The type of the document in `internal/runplane/terraform`, strict to read
- [x] 1.2 `Evidence.At`, the maximum age of a placement, `evidence_stale`, `observed_at`; the conformance test covers dated evidence
- Files: `internal/runplane/`, `internal/capacity/phase.go`, `internal/store/observe.go`, `internal/server/{observer,read,config}.go`
- Requirements: run-plane: Evidence has a time; capacity-observation: Age is visible; capacity-lifecycle: Ready needs evidence of what exists; Dated evidence; Conditions name their source; Release ends when the resources are gone
- Depends on: record-executions 3, add-offerings-and-placements 2
- Proof: `mise run test`

## 2. The program a2p-terraform (a2p-3u7.2)

- [x] 2.1 `plan`, `apply`, `finish`, `refresh`, with real Terraform and a stand-in for the cluster in the tests
- [x] 2.2 The table of releases in the design, row by row; failure of one, two applies at the same time, settings to forget, a lock that is too old, a resource with another `uid`, one that was deleted by hand, a replacement, a `git` that fails, a tag called `main`, an expression, a sensitive value, a killed process
- [x] 2.3 The root module of a namespace with its `root.json` and `find`, and a test that searches its state for secrets
- Files: `cmd/a2p-terraform/`, `internal/runplane/terraform/request.go`, `terraform/modules/kubernetes/namespace/1/`
- Requirements: terraform-execution: One state per Capacity; New versions of a root module change nothing by themselves; An execution converges on the newest main; A release that has not ended is tried again; An execution publishes evidence; The end needs proof; What exists is looked at on a schedule; What an interrupted execution left is taken over; What holds data is made once; What is in use is not removed; The place is the one that was meant
- Depends on: 1
- Proof: `mise run check`

## 3. Pipeline out of reach (a2p-3u7.3)

- [ ] 3.1 The project `a2p-pipelines`, the settings and the protected tags of `root/a2p`, a2p's account as its Reporter, runners of the project; made and pushed by `scripts/gitlab.sh`
- [ ] 3.2 The jobs with the image by digest, the two identities, artifacts, the schedule, no automatic cancellation, the claims of the token; the image, and RBAC for what `find` reads
- Files: `templates/`, `.gitlab-ci.yml`, `platform/gitlab-runner/`, `platform/terraform-image/`, `scripts/{gitlab,gitlab_test,platform,platform_test,terraform_test,a2p}.sh`
- Requirements: terraform-execution: A request brings data and no code; The pipeline is out of a2p's reach; Tokens of a job are for one placement and one command; The plan is on the merge request; What exists is looked at on a schedule; agent-access: GitLab limits the server
- Depends on: 2
- Proof: `mise run check && scripts/platform.sh up`

## 4. Format 2 of the module terraform (a2p-3u7.4)

- [x] 4.1 The file, the search for the newest evidence, the table of executions; the artifact in `internal/gitlab`; the permission of the token
- [x] 4.2 `namespace` with both formats; live resources
- Files: `internal/runplane/terraform/`, `internal/gitlab/`, `scripts/a2p.sh`
- Requirements: terraform-execution: An execution publishes evidence; The end needs proof; capacity-namespace: A namespace with a state of its own; Live evidence outranks the document; File of a namespace; Execution of a namespace; run-plane: Evidence has a time
- Depends on: 1, add-offerings-and-placements 3
- Proof: `mise run check`

## 5. Proof on the cluster (a2p-3u7.5)

- [ ] 5.1 The scenario `terraform` extended by the points of the design's acceptance, all but the sixth; its former checks for format 1 stay
- [ ] 5.2 A job's pod killed during a creation and during a release; two merges within a second
- Files: `scripts/e2e.py`
- Requirements: terraform-execution: all; capacity-namespace: all; capacity-lifecycle: all; capacity-observation: Age is visible; agent-access: all
- Depends on: 3, 4
- Proof: `scripts/e2e.sh terraform && scripts/e2e.sh all`

## 6. Documentation, review and archive (a2p-3u7.6)

- [ ] 6.1 `docs-curator`: the program, the document and its members, how to write a root module, ADR-0005 and `providing-resources.md`
- [ ] 6.2 A fresh reviewer tries to run code or to read another state from a branch; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: terraform-execution: all; run-plane: all; capacity-namespace: all; capacity-lifecycle: all; capacity-observation: all; agent-access: all
- Depends on: 5
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
