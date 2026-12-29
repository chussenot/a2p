# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes. None needs anything from outside.

## 1. Clusters in the configuration and in the run plane (a2p-83r.1)

- [ ] 1.1 `clusters`, the member `cluster` of a placement, their checks; a client for each; the module is given what it reads with
- [ ] 1.2 A cluster that did not answer in time is not asked for 30 seconds; the others are observed as before
- [ ] 1.3 The namespace of an attachment and of an access; the record of the cluster, with its migration
- [ ] 1.4 `/readyz`, the metric of the calls, the alert
- Files: `internal/kube/`, `internal/capacity/placement.go`, `internal/runplane/`, `internal/server/`, `internal/store/`, `cmd/a2p/`, `platform/alerts/`
- Requirements: capacity-offerings: all; serve-command: Health and readiness
- Depends on: operate-control-plane 3, run-crossplane-on-aws 3
- Proof: `mise run check`

## 2. Proof on two clusters (a2p-83r.2)

- [ ] 2.1 The scenario `clusters`: points 2, 3 and 5 of the design's acceptance, with a second kind cluster that has an Argo CD and a placement, and nothing more
- Files: `scripts/{e2e.py,kind.sh}`, `platform/`
- Requirements: capacity-offerings: A placement can be in another cluster; serve-command: Health and readiness
- Depends on: 1
- Proof: `scripts/e2e.sh clusters`

## 3. Documentation, review and archive (a2p-83r.3)

- [ ] 3.1 `docs-curator`: the configuration, how to add a cluster, what a silent one looks like
- [ ] 3.2 A fresh reviewer; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-offerings: all; serve-command: all
- Depends on: 2
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
