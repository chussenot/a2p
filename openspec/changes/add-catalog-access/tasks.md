# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Readers in the registry (a2p-4sx.1)

- [x] 1.1 The migration: readers and their credentials, apart from agents, which the server's role cannot change; the three types of events of their administration, with the reader's id and no token
- [x] 1.2 `a2p reader create | list | inspect | rotate-token | revoke`, with tests that run the built command; a rotation of a revoked reader is refused; the events name the credentials that end
- Proof: `mise run test`

## 2. The catalog (a2p-4sx.2)

- [ ] 2.1 `docs/catalog/v1/`: schema and OpenAPI; samples validated in the tests
- [ ] 2.2 The two operations, paging, a `limit` outside its bounds, an unknown and a repeated parameter, `depends_on`, `merge_request`, the `redis` of an owner of the former version, the three-minute rule; the read-only transaction
- [ ] 2.3 Tests: a reader on the agents' operations, an agent on the catalog, every other method, a statement that writes in a reader's transaction, an upstream that fails every call, a database that does not answer (503), a query that fails (500), a bad limit without a token, a name that ends and returns during a traversal, an entry before its first observation, the profile without the catalog, the request log with the reader
- Proof: `mise run test`

## 3. Proof on the cluster (a2p-4sx.3)

- [ ] 3.1 The scenario `catalog` of `scripts/e2e.py`, the six steps of the design, in `scripts/e2e.sh all`
- Proof: `scripts/e2e.sh catalog`, then `scripts/e2e.sh all` with more checks than before and none removed

## 4. Documentation (a2p-4sx.4)

- [ ] 4.1 Reference of the catalog and of `a2p reader`; how to give Backstage its token; `docs-curator`
- Proof: `mise run check-docs && mise run docs-build`

## 5. Review and archive (a2p-4sx.5)

- [ ] 5.1 A fresh reviewer reads the merged diff for credentials, authorization and compatibility; every finding is corrected or written as a limit
- [ ] 5.2 The specifications are synchronized and the change is archived
- Proof: `openspec validate --all --strict`
