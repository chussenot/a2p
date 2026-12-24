# Tasks

Each numbered section is one bead.

## 1. Capacity model and phases (a2p-mjx.1)

- [x] 1.1 `internal/capacity`: ids, the registry of kinds with `namespace`, strict parameters and limits; table tests cover every invalid name, type and range (`go test ./internal/capacity`)
- [x] 1.2 The record of a request, its digests and its parsing; tests cover hostile text and a record that is not ours
- [x] 1.3 The phase and conditions as one pure function; a test has one case per row of the design's table and one per scenario of `capacity-lifecycle`

## 2. Terraform reads Capacity files (a2p-mjx.2)

- [x] 2.1 `terraform/platform/capacity.tf` reads `capacity/*.json`, with the owner annotation and a precondition on the shape; `scripts/terraform_test.sh` plans a valid file and refuses two malformed ones
- [x] 2.2 `docs/how-to/provide-resources-with-terraform.md` mentions the directory; `mise run check-docs` and `docs-build` pass

## 3. GitLab and Kubernetes clients (a2p-mjx.3)

- [x] 3.1 `internal/gitlab`: the reads of the design and the two writes, with time limits, token read at each call, and errors sorted into not found, refused, unavailable and ambiguous; tests use a stand-in server
- [x] 3.2 `TestOnlyWrites` fails when the package gains another method than GET, or a third write
- [x] 3.3 `internal/kube`: `get` of one object; tests cover absent, refused and unavailable

## 4. UCP (a2p-mjx.4)

- [x] 4.1 `docs/ucp/2026-12-24/capacity.json` and `rest.openapi.json`, published by the documentation site; `mise run docs-build` has them in `site/`
- [x] 4.2 `internal/ucp`: business profile with ETag and caching, `UCP-Agent`, resolution with its address rules, negotiation, envelopes; tests cover each scenario of `ucp-discovery`
- [x] 4.3 The official schemas of `v2026-08-25` as test data with their licence, and `scripts/ucp_test.sh`, in `mise run test`, which checks the profile against them and applies the authority derivation

## 5. The server process (a2p-mjx.5)

- [x] 5.1 `a2p serve`: configuration, TLS rules, timeouts, request ids, logs, `/healthz`, `/readyz`, stop on a signal; tests cover each scenario of `serve-command` except the restart
- [x] 5.2 Bearer authentication and the profile binding; tests prove that no upstream call precedes them and that no token is logged
- [x] 5.3 `docs/reference/cli.md` has the command and every configuration field; `mise run check-docs` passes

## 6. Reading Capacity (a2p-mjx.6)

- [x] 6.1 `GET /kinds`, `GET /capacities`, `GET /capacities/{id}` with the evidence of Terraform; contract tests cover each scenario of `capacity-namespace` and the unavailable upstreams
- [x] 6.2 `scripts/ucp_test.sh` checks an answer of every read, and every outcome and error a read can have, against the published schemas
- [x] 6.3 `docs/reference/capacity-api.md`: operations, phases, codes, and what of UCP is verified or not

## 7. Requests (a2p-mjx.7)

- [x] 7.1 `POST /capacities`, `PUT /capacities/{id}`, `POST /capacities/{id}/release` with the policy, ownership and the order of the checks; contract tests cover each scenario of `capacity-api` and `agent-access` that writes
- [x] 7.2 Replay, key reuse, unfinished requests, competing requests and the limit on open changes; contract tests cut the connection after the commit and after the merge request, and run two servers at once under `-race`
- [x] 7.3 The audit line; a test checks its fields for an accepted and a refused request
- [x] 7.4 `scripts/ucp_test.sh` checks the receipts and every outcome and error of a write against the published schemas; `docs/reference/capacity-api.md` has them

## 8. Credentials and platform (a2p-mjx.8)

- [ ] 8.1 `scripts/gitlab.sh pull`, and `push` that explains a GitLab ahead of GitHub; `push` also forbids squashing in the project, which would lose the agent's authorship; a test with two local repositories covers both scenarios of "Accepted requests return to GitHub"
- [ ] 8.2 `platform/a2p/` with the read-only identity and its Application; `scripts/platform_test.sh` fails if a verb other than `get`, or Secrets, is granted
- [ ] 8.3 `scripts/a2p.sh setup` makes the GitLab account, its fine-grained token, the Kubernetes token, the certificate and an example configuration, and can be run again without touching an existing configuration; `mise run serve` starts the server with them
- [ ] 8.4 `docs/how-to/run-the-server.md`; the documented commands start a server whose `/readyz` answers 200; it has the owner's round trip to GitHub

## 9. End to end with Terraform (a2p-mjx.9)

- [ ] 9.1 `scripts/e2e.sh terraform`, `mise run e2e`: discovery with the official `core` conformance tests, request, refusals of the policy, merge by the owner, pipeline, `ready`, change, drift, a failed apply and its recovery, a rejected request, replay across a restart, release to `released`; it refuses to start when a Capacity exists, restores the first project on any exit, exits with 0 and prints the evidence
- [ ] 9.2 The same run asserts that GitLab and Kubernetes refuse the server's credentials every write but the two, and that the server's log has no token
- [ ] 9.3 `docs/how-to/request-capacity.md` for an agent's author, written from the run

## Workflow follow-up

- Independent review of the merged change against these specs, then `openspec archive`.
