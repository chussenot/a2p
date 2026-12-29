# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Write down today's behaviour (a2p-4sb.1)

- [x] 1.1 Golden files of the nine kinds: for each, one Capacity with the least and one with the greatest parameters, and for `attachment` one per service, written by the code of `main`
- [x] 1.2 For the rows of the tables of tests of `observe`, `cache`, `group`, `attachment` and `delivery`: check that each states phase, reason and message, and add what is missing
- [x] 1.3 The state of `scripts/e2e.sh all` on `main` before the move, group by group, in the notes of this bead; a fault found there gets a bead of its own
- Files: `internal/capacity/testdata/files/`, `internal/capacity/files_test.go`, `internal/server/*_test.go`
- Requirements: run-plane: Existing Capacities do not notice modules
- Depends on: none
- Proof: `mise run test`

## 2. The contract, the registry and the conformance test (a2p-4sb.2)

- [x] 2.1 `internal/runplane`: the types and the interface of the design, the interfaces of what a module reads, the helper that reads resources and stops at the first silence
- [x] 2.2 `NewRegistry` with its checks, all faults at once
- [x] 2.3 `runplanetest.Run`; the test of the imports, which also finds a module that does not call it
- [x] 2.4 Tests with modules made for them: each fault of the registry, each rule of the conformance test broken once
- Files: `internal/runplane/`, `internal/runplane/runplanetest/`
- Requirements: run-plane: A module writes to nothing; The registry is checked before the server listens; Every module passes one conformance test; The same Capacity gives the same file; A module returns evidence and no phase; An engine that is silent is unknown
- Depends on: 1
- Proof: `mise run test`

## 3. The module argocd (a2p-4sb.3)

- [x] 3.1 `cache`, the five services and `attachment`: formats, connection, delivery, health and the rules of an attachment; the tests of the formats move with them
- [x] 3.2 The delivery of a directory by a parent Application, exported for the module `crossplane`
- Files: `internal/runplane/argocd/`, `internal/capacity/{kind,attachment,mysql,postgresql,rabbitmq,kafka}.go`, `internal/server/{cache,attachment,delivery}.go`
- Requirements: run-plane: The control plane reaches an engine through a module only; Existing Capacities do not notice modules
- Depends on: 2
- Proof: `mise run test`

## 4. The modules crossplane and terraform (a2p-4sb.4)

- [x] 4.1 `gitlab-group` with Crossplane's object and its health
- [x] 4.2 `namespace` with the search for the pipeline, the comparison of quantities and the three resources
- Files: `internal/runplane/crossplane/`, `internal/runplane/terraform/`, `internal/server/{group,observe}.go`, `internal/capacity/kind.go`
- Requirements: run-plane: The control plane reaches an engine through a module only; Existing Capacities do not notice modules
- Depends on: 3
- Proof: `mise run test`

## 5. Put together (a2p-4sb.5)

- [x] 5.1 `cmd/a2p/modules.go` names the three; `serve`, `registry import` and the administrator's release use the registry
- [x] 5.2 `server` and `store` without `capacity.Lookup(...).Executes`, `Provisioner` and the table `observers`; the store gets the sources of the conditions as a function when it is opened
- [x] 5.3 The rules of the imports in force for all packages; the kind of `version_test.go` with a module of its own, through every operation
- [x] 5.4 The outdated comment at the head of `internal/server/config.go`
- Files: `cmd/a2p/`, `internal/server/`, `internal/store/`
- Requirements: run-plane: The control plane reaches an engine through a module only; The registry is checked before the server listens
- Depends on: 4
- Proof: `mise run check`

## 6. Proof on the cluster (a2p-4sb.6)

- [x] 6.1 Upgrade in place: living Capacities of each kind made with the version before, then this one: no event, same phases, a change and a release of each; then the version before again
- [x] 6.2 Every scenario, with no line of `scripts/e2e.py` removed or loosened
- Files: `scripts/e2e.py` (the scenario `upgrade`, new)
- Requirements: run-plane: Existing Capacities do not notice modules; An engine that is silent is unknown
- Depends on: 5
- Proof: `scripts/e2e.sh upgrade && scripts/e2e.sh all`

## 7. Documentation (a2p-4sb.7)

- [ ] 7.1 `docs/explanation/control-plane.md`: the planes, and a diagram that shows all engines; how to add a kind or a module, in place of what is said of `kind.go`
- [ ] 7.2 `docs-curator`
- Files: `docs/`, `CLAUDE.md` (the overview of the packages)
- Requirements: run-plane: Every module passes one conformance test
- Depends on: 5
- Proof: `mise run check-docs && mise run docs-build`

## 8. Review and archive (a2p-4sb.8)

- [ ] 8.1 A fresh reviewer reads the merged diff for a behaviour that changed; every finding is corrected
- [ ] 8.2 The specification is synchronized and the change is archived
- Files: `openspec/`
- Requirements: run-plane: all
- Depends on: 6, 7
- Proof: `openspec validate --all --strict`
