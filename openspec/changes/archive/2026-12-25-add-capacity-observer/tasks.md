# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Observe and record (a2p-0hz.1)

- [x] 1.1 Migration: the columns of `capacity`; `internal/store`: due, lease, record with events, failure, end
- [x] 1.2 The observer over the existing evidence; the interval; the conclusion of requests with the pipeline
- [x] 1.3 Tests on PostgreSQL and fake upstreams for each scenario of `capacity-observation` and of its events
- Proof: `mise run test`

## 2. Answer from the registry (a2p-0hz.2)

- [x] 2.1 `GET /capacities/{id}` and `GET /capacities` from the database, with the age; 200 reads make no upstream call
- [x] 2.2 The code that read GitLab for an inspection and that nothing uses any more is removed
- Proof: `mise run test`, `scripts/ucp_test.sh` with unchanged schemas

## 3. End to end (a2p-0hz.3)

- [x] 3.1 `scripts/e2e.sh observe`: ready without a read, degraded and back, Terraform in part and repaired, Argo CD paused after a merge then resumed, a group that Crossplane cannot make, GitLab stopped for 4 minutes, Kubernetes unreachable, one of two servers killed, change by hand on `main`
- [x] 3.2 `scripts/e2e.sh terraform crossplane argocd recovery` still passes
- Proof: those two commands, exit 0

## 4. Documentation (a2p-0hz.4)

- [x] 4.1 The pages of the design
- Proof: `mise run check-docs`, `mise run docs-build`

## Workflow follow-up

- a2p-0hz.5: independent review of the merged change, then `openspec archive`.
