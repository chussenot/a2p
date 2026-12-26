# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. The workspace (a2p-wqh.1)

- [ ] 1.1 Yarn in `mise.toml` and `mise.lock`, beside the Node that is there; `backstage/` with the minimal application and `@playwright/test` pinned in its lockfile; types and lint inside `mise run lint`, tests and build inside `mise run test`, each after `yarn install --immutable`; `mise run build` unchanged; `backstage` among the paths that `scripts/e2e.sh` wants committed
- [ ] 1.2 `mise run trim` and the documentation of resources know the dependencies
- Proof: `mise run check`

## 2. The entity provider (a2p-wqh.2)

- [ ] 2.1 The module: configuration, token from a file, paging, the mapping of the design, full replacement
- [ ] 2.2 Tests: the mapping of each kind with the names of the annotations, a failed reading, a 401 and a 503 keep the entities, an `http` address and an unknown certificate send no token, the Group's display name, an invalid answer is refused, no token in a log; samples validated against `docs/catalog/v1/catalog.json`
- Proof: `mise run test`

## 3. The card (a2p-wqh.3)

- [ ] 3.1 The card on a Resource and on a Component with the annotation; stale and not found
- [ ] 3.2 Tests of both forms, of a stale phase, of a dependency that is not there, of a page left open and of a name that no Capacity has; no element that changes something
- Proof: `mise run test`

## 4. Proof against a running server (a2p-wqh.4)

- [ ] 4.1 The scenario `backstage` of `scripts/e2e.py`, which installs the dependencies from the lock file first, the five steps of the design, with the screenshot; in `scripts/e2e.sh all`
- Proof: `scripts/e2e.sh backstage`, then `scripts/e2e.sh all` with more checks than before and none removed

## 5. Documentation (a2p-wqh.5)

- [x] 5.1 How to add the module and the plugin to a Backstage, with the reader's token; reference of the entities and annotations; what the test application is not; `docs-curator`
- Proof: `mise run check-docs && mise run docs-build`

## 6. Review and archive (a2p-wqh.6)

- [ ] 6.1 A fresh reviewer reads the merged diff for credentials, authorization and compatibility; every finding is corrected or written as a limit
- [ ] 6.2 The specifications are synchronized and the change is archived
- Proof: `openspec validate --all --strict`
