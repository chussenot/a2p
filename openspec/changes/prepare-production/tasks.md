# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. All need environments and people of the company.

## 1. Two trust domains (a2p-ifm.1)

- [ ] 1.1 A client of Kubernetes per placement; two local clusters are enough to test it
- [ ] 1.2 The environments of the design, prepared with their administrators; the attempts between them as the scenario `isolation`
- Files: `internal/kube/`, `internal/server/config.go`, `cmd/a2p/modules.go`, `terraform/bootstrap/`, `scripts/e2e.py`
- Requirements: production-readiness: Trust domains do not reach each other; capacity-offerings: A placement can be in another cluster; Placements are declared
- Depends on: run-crossplane-on-aws 5, add-object-storage-on-gcp 4, operate-control-plane 5, human production-environments
- Proof: `scripts/e2e.sh isolation`

## 2. Cost (a2p-ifm.2)

- [ ] 2.1 The step `cost` of the scenarios: each resource that a2p made has the tags, read from the cloud
- [ ] 2.2 The names of tags and labels as values of a placement; the report, with the mapping from owners to cost centres beside it
- Files: `terraform/modules/`, `platform/*-aws/`, `platform/*-gcp/`, `internal/capacity/placement.go`, `scripts/e2e.py`, `docs/how-to/`
- Requirements: production-readiness: Every cost has an owner
- Depends on: 1, human cost-labels
- Proof: `scripts/e2e.sh cost`

## 3. Rehearsals (a2p-ifm.3)

- [ ] 3.1 Each loss of the design's table, by another person: who, when, how long, in the record; a check of the documentation that every line of the record has evidence or the owner's acceptance
- Files: `docs/how-to/`, `docs/reference/production-readiness.md`, `scripts/check-docs.sh`
- Requirements: production-readiness: Recovery was done by someone else; Readiness is a record of evidence
- Depends on: 1, add-managed-postgresql 4
- Proof: `mise run check-docs`

## 4. Reference scenarios with teams (a2p-ifm.4)

- [ ] 4.1 For each scenario a team, its numbers and its result; the needs that are left as changes
- Files: `openspec/changes/`, `docs/reference/production-readiness.md`
- Requirements: production-readiness: Needs come from teams
- Depends on: 1, human reference-teams
- Proof: `mise run check-docs`

## 5. The record (a2p-ifm.5)

- [ ] 5.1 Every line with its evidence; the review of the security team; the owner's decision; the README; the change is archived
- Files: `docs/reference/production-readiness.md`, `README.md`, `openspec/`
- Requirements: production-readiness: all; capacity-offerings: all
- Depends on: 2, 3, 4
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
