# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Metrics and alerts (a2p-94g.1)

- [x] 1.1 The ADR for the library; the metrics, their address, the query for Capacities; a test of the labels
- [x] 1.2 The rules with their tests; `promtool` pinned; a page per alert
- Files: `internal/server/`, `internal/store/`, `platform/alerts/`, `docs/`, `mise.toml`
- Requirements: control-plane-operation: Metrics; Alerts lead to a page
- Depends on: run-terraform-per-capacity 4
- Proof: `mise run check`

## 2. Limit on Capacities (a2p-94g.2)

- [x] 2.1 The policy, the count in the transaction, two servers at once
- Files: `internal/capacity/policy.go`, `internal/store/request.go`
- Requirements: agent-access: Limit on the number of Capacities
- Depends on: add-offerings-and-placements 3
- Proof: `mise run test`

## 3. a2p in the cluster (a2p-94g.3)

- [x] 3.1 `/servez`; the networks of agents' profiles
- [x] 3.2 Image, Deployment, budget, the job of the migration, the projected token; `scripts/a2p.sh cluster`, and `setup` keeps working for development
- [x] 3.3 The renewal of the GitLab token
- [x] 3.4 The backup on a schedule
- Files: `platform/a2p-server/`, `platform/a2p-database/`, `platform/apps/`, `cmd/a2p-renew/`, `scripts/{a2p,database,gitlab,platform}.sh`, `internal/server/{config,health}.go`, `internal/ucp/resolver.go`
- Requirements: control-plane-operation: Losing one server is not noticed; Credentials are renewed before they end; A backup is worth its restore; serve-command: Whether agents can be served; ucp-discovery: Only registered and public profile addresses
- Depends on: 1
- Proof: `mise run check && scripts/platform.sh up`

## 4. Rollout (a2p-94g.4)

- [x] 4.1 A fixed revision in placements of the local platform; `scripts/rollout.sh` for versions and settings, with its test, for Argo CD and Terraform; the list of revisions, before and after
- Files: `scripts/rollout.sh`, `platform/a2p/`, `internal/runplane/argocd/`
- Requirements: run-plane: A new version reaches Capacities step by step
- Depends on: add-offerings-and-placements 4, run-terraform-per-capacity 4
- Proof: `mise run check`

## 5. Proof on the cluster (a2p-94g.5)

- [ ] 5.1 The scenario `operation`: the five points of the design's acceptance
- Files: `scripts/e2e.py`
- Requirements: control-plane-operation: all; agent-access: Limit on the number of Capacities; run-plane: A new version reaches Capacities step by step; serve-command: all
- Depends on: 2, 3, 4
- Proof: `scripts/e2e.sh operation && scripts/e2e.sh all`

## 6. Documentation, review and archive (a2p-94g.6)

- [ ] 6.1 `docs-curator`: how to run a2p in a cluster, the pages of the alerts, the rollout
- [ ] 6.2 A fresh reviewer; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: control-plane-operation: all; agent-access: all; run-plane: all; serve-command: all
- Depends on: 5
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
