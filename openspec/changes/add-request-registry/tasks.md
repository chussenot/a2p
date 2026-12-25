# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Tables, states and leases (a2p-atw.1)

- [ ] 1.1 Migration: `capacity`, `request`, `follower`, the three unique indexes, the grants
- [ ] 1.2 `internal/store`: accept, lease, record each step of the delivery, decide, supersede, end and revive a Capacity, each with its events
- [ ] 1.3 Tests on PostgreSQL: each transition and each forbidden one; 20 acceptances at once; a lease that ended; a write with a former `attempts`
- Proof: `mise run test`

## 2. Accept and deliver (a2p-atw.2)

- [ ] 2.1 The record, the commit, the branch and the file with the ids; `CreateCommit` returns the commit; the merge request of a branch without a search
- [ ] 2.2 The three writes through the registry; the deliverer in the background; the process-wide lock and the searches for replays removed
- [ ] 2.3 Contract tests for each scenario of `capacity-requests` and `request-registry`, with a fault at each row of the design's table
- Proof: `mise run test`; `scripts/ucp_test.sh` with unchanged schemas

## 3. Follow the decisions (a2p-atw.3)

- [ ] 3.1 The follower and its place, pages included; reopening, conflict, unknown requests; `read.go` finds the changes of a Capacity in the registry
- [ ] 3.2 `a2p agent update --name`; the exemption leaves `scripts/a2p.sh`
- Proof: `mise run test`

## 4. Import (a2p-atw.4)

- [ ] 4.1 `a2p registry import`, with and without `--apply`; tests of the upgrade, of a file put back on `main`, of a restore and of an agent newer than the backup
- Proof: `mise run test`

## 5. End to end (a2p-atw.5)

- [ ] 5.1 The relay in front of GitLab in `scripts/e2e.py`
- [ ] 5.2 `scripts/e2e.sh recovery`: same key, other payload, one name from two agents through two servers, lost answers, server killed before the commit, after the commit and after the merge request, GitLab stopped, database stopped, agent revoked meanwhile, merged before its number was recorded, decisions taken while no server ran, a merge request deleted, a creation reverted on `main` and its name requested again, GitLab filled from a bundle, restore followed by the import
- [ ] 5.3 `scripts/e2e.sh terraform crossplane argocd` still passes
- Proof: those two commands, exit 0

## 6. Documentation (a2p-atw.6)

- [ ] 6.1 The pages of the design
- Proof: `mise run check-docs`, `mise run docs-build`

## Workflow follow-up

- a2p-atw.7: independent review of the merged change, then `openspec archive`.
