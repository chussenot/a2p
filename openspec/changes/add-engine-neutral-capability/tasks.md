# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. Schemas of 2027-01-01 (a2p-7bz.1)

- [x] 1.1 `docs/ucp/2027-01-01/`: schemas, OpenAPI, samples; a test that the files of the former versions did not change
- [x] 1.2 The profile and the negotiation with three versions
- Files: `docs/ucp/2027-01-01/`, `internal/ucp/`
- Requirements: ucp-discovery: Business profile; The latest common version of three; capacity-api: A later kind needs no version
- Depends on: separate-run-plane 5
- Proof: `mise run test`

## 2. Answers of 2027-01-01 (a2p-7bz.2)

- [x] 2.1 `Connection` of a module in the general form, with the contract tests, and the two closed forms made from it
- [x] 2.2 One function per version for a kind, a Capacity, an event; plans with region and residency
- [x] 2.3 Samples of the former versions, taken before 2.1, compared after it
- Files: `internal/runplane/`, `internal/server/{catalog,read,history,write}.go`
- Requirements: capacity-api: No engine in 2027-01-01; One state in every version; Plans are described; One form for a connection; Kinds; Inspect a Capacity; Business outcomes; A connection is a reference; capacity-lifecycle: Conditions name their source
- Depends on: 1, add-offerings-and-placements 3
- Proof: `mise run check`

## 3. References and versions (a2p-7bz.3)

- [x] 3.1 The check of a creation with the negotiated version; a test kind that is attachable and later
- Files: `internal/capacity/{kind,attachment}.go`, `internal/server/write.go`
- Requirements: capacity-attachment: A reference is of the negotiated version
- Depends on: 1
- Proof: `mise run test`

## 4. Proof, documentation, review and archive (a2p-7bz.4)

- [ ] 4.1 The scenario `agents` with a third agent of `2027-01-01`; the words that must not be in its answers
- [ ] 4.2 `docs-curator`: the reference, what a client has to do to move
- [ ] 4.3 A fresh reviewer compares the versions; every finding is corrected; the change is archived
- Files: `scripts/e2e.py`, `docs/`, `openspec/`
- Requirements: capacity-api: all; ucp-discovery: all; capacity-attachment: all; capacity-lifecycle: all
- Depends on: 2, 3
- Proof: `scripts/e2e.sh agents redis && mise run check-docs && mise run docs-build && openspec validate --all --strict`
