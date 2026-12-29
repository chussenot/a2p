# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Formats in the contract (a2p-9q2.1)

- [x] 1.1 `Format` in `Description` and `Order`; the three modules say 1; the conformance test covers a module with two formats
- Files: `internal/runplane/`
- Requirements: run-plane: A module reads every format it ever wrote
- Depends on: separate-run-plane 5
- Proof: `mise run test`

## 2. Module and format of a Capacity (a2p-9q2.2)

- [x] 2.1 Migration `0009`; the acceptance and the import record both; delivery, observation, change and release use them
- [x] 2.2 The check of the living Capacities at the start; work is handed out by module and format, tested with two registries on one database
- [x] 2.3 Migration tested on a database of the version before, with a Capacity of each kind and requests with a pipeline; then the statements of the version before, with the server's role
- [x] 2.4 `docs/explanation/run-plane/migration.md` and the design agree with `database`: a migration only adds
- Files: `internal/store/`, `internal/server/{write,import,observer}.go`, `cmd/a2p/`
- Requirements: capacity-execution: The way a Capacity is made is recorded; run-plane: A living Capacity has its module; A server works on what it can read
- Depends on: 1
- Proof: `mise run test`

## 3. Executions (a2p-9q2.3)

- [x] 3.1 `Run` as designed, from the three modules, with the times of jobs and operations
- [x] 3.2 Recorded by the observer until the request is concluded; the run in the events that conclude it; `a2p capacity show`
- [x] 3.3 The samples of both released versions are unchanged
- Files: `internal/runplane/`, `internal/gitlab/`, `internal/store/`, `internal/server/observer.go`, `cmd/a2p/`
- Requirements: capacity-execution: The execution of a request is recorded; A repeated execution can be seen afterwards; An administrator can follow a request into its engine; capacity-observation: Requests are concluded from evidence
- Depends on: 2
- Proof: `mise run check`

## 4. Proof on the cluster (a2p-9q2.4)

- [x] 4.1 In the scenarios `terraform`, `crossplane` and `argocd`: the execution of the request, a job canceled and run again
- [x] 4.2 A database with the Capacities of the version before, migrated in place while its server runs
- Files: `scripts/e2e.py`
- Requirements: capacity-execution: all; run-plane: A living Capacity has its module; A server works on what it can read
- Depends on: 3, separate-run-plane 6
- Proof: `scripts/e2e.sh terraform crossplane argocd recovery observe upgrade`

## 5. Documentation, review and archive (a2p-9q2.5)

- [x] 5.1 `docs-curator`: the command, the database, the module's formats
- [ ] 5.2 A fresh reviewer reads the merged diff for lost records and for answers that changed; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-execution: all; run-plane: all; capacity-observation: all
- Depends on: 4
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
