# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Offerings and placements in the domain (a2p-m38.1)

- [x] 1.1 Types, checks and the choice; the plans of the code as offerings of `local`
- [x] 1.2 The policy: `placements`, declared plans, one test per row of the design's table
- Files: `internal/capacity/{offering,placement,plan,policy}.go`
- Requirements: capacity-offerings: Placements are declared; Offerings are declared; The control plane chooses the placement; agent-access: A policy opens placements; A policy lists the values an agent may use
- Depends on: separate-run-plane 5
- Proof: `mise run test`

## 2. Configuration and registry (a2p-m38.2)

- [x] 2.1 The two members of the configuration; every fault with its message
- [x] 2.2 The registry with several modules for a kind, and its checks of offerings, placements, directories and of what connects to a service
- Files: `internal/server/config.go`, `internal/runplane/registry.go`, `cmd/a2p/`
- Requirements: capacity-offerings: Placements are declared; Offerings are declared; run-plane: A kind can have several modules; The registry is checked before the server listens
- Depends on: 1, record-executions 3
- Proof: `mise run test`

## 3. Acceptance, record and import (a2p-m38.3)

- [x] 3.1 Migration `0010`; the choice, the settings and the identity of the placement in the transaction; work handed out by placement; kinds and refusals as specified; the administrator's output
- [x] 3.2 A removed offering, a missing placement, a name taken at another path, the placement of an attachment
- [x] 3.3 The record with module, placement, format and `uid`; an import, which keeps the `uid`, from paths and from merge requests
- Files: `internal/store/`, `internal/server/{write,catalog,import}.go`, `cmd/a2p/`
- Requirements: run-plane: Work is handed out by placement too; capacity-offerings: The name of a placement stands for one place; A file states what its offering meant; The control plane chooses the placement; An agent does not see where; An offering ends in an orderly way; An attachment is where its service is; Git alone gives back the placement; capacity-lifecycle: Desired state is the file on main; capacity-redis: Parameters of a redis; capacity-postgresql: Parameters of a postgresql; capacity-mysql: Parameters of a mysql; capacity-rabbitmq: Parameters of a rabbitmq; capacity-kafka: Parameters of a kafka
- Depends on: 2
- Proof: `mise run check`

## 4. Format 2 of the module argocd (a2p-m38.4)

- [x] 4.1 Project, repository, revision and settings from the order; read back from the file, and kept by a change
- [x] 4.2 `platform/`: a parent Application for each placement, two projects, the scripts that know the parents
- [ ] 4.3 The admission policy on Applications with its lists of sources and of values, tried with every golden file, with each forbidden member and with a name of the platform
- Files: `internal/runplane/argocd/`, `internal/capacity/record.go`, `platform/apps/`, `platform/a2p/`, `capacity/`, `scripts/{platform,gitlab,platform_test}.sh`
- Requirements: capacity-offerings: A file states what its offering meant; A requested Application is what a2p would have written; gitops-source: GitLab is Argo CD's only source; capacity-attachment: File of an attachment; capacity-redis: File of a redis; capacity-postgresql: File of a postgresql; capacity-mysql: File of a mysql; capacity-rabbitmq: File of a rabbitmq; capacity-kafka: File of a kafka
- Depends on: 3
- Proof: `mise run check`

## 5. Proof on the cluster (a2p-m38.5)

- [ ] 5.1 The scenario `placements`: the five points of the design's acceptance, and Applications of requested files that name another project, follow a branch or have a second source, refused
- Files: `scripts/e2e.py`, `scripts/a2p.sh`
- Requirements: capacity-offerings: all; agent-access: all; run-plane: A kind can have several modules; Work is handed out by placement too; capacity-attachment: all; gitops-source: all
- Depends on: 4
- Proof: `scripts/e2e.sh placements && scripts/e2e.sh all`

## 6. Documentation, review and archive (a2p-m38.6)

- [ ] 6.1 `docs-curator`: reference of configuration and policy; how to offer something, open it, close it
- [ ] 6.2 A fresh reviewer looks for a way in which a change of the configuration gives an agent something; every finding is corrected; the change is archived
- Files: `docs/`, `openspec/`
- Requirements: capacity-offerings: all; agent-access: all; capacity-lifecycle: all; run-plane: all; capacity-redis: all; capacity-postgresql: all; capacity-mysql: all; capacity-rabbitmq: all; capacity-kafka: all; capacity-attachment: all; gitops-source: all
- Depends on: 5
- Proof: `mise run check-docs && mise run docs-build && openspec validate --all --strict`
