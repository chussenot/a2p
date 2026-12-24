# Tasks

Each numbered section is one bead.

## 1. Delivery through the checkout (a2p-269.1)

- [ ] 1.1 The execution evidence from a parent Application, one function with the design's table; one test case per row and per scenario of `checkout-delivery`
- [ ] 1.2 `platform/apps/a2p-groups.yaml` and `platform/a2p-groups/namespace.yaml`; `scripts/platform.sh up` does not wait for it and `down` deletes it before the provider; `scripts/platform_test.sh` checks both, and refuses a sync wave in the directory

## 2. The kind `gitlab-group` (a2p-269.2)

- [ ] 2.1 The kind in the registry, its file and its evidence; contract tests cover each scenario of `capacity-gitlab-group`, and `scripts/ucp_test.sh` its answers
- [ ] 2.2 `get` on Applications in `argocd` and on groups in `a2p-groups` for the server; `scripts/platform_test.sh` still finds no other verb
- [ ] 2.3 The kind in `docs/reference/capacity-api.md` and the schemas, and the step of the owner in `docs/how-to/request-capacity.md`; `mise run check-docs` and `docs-build` pass

## 3. End to end with Crossplane (a2p-269.3)

- [ ] 3.1 `scripts/e2e.sh crossplane` as in the design; it exits with 0 and prints the evidence, and `scripts/e2e.sh terraform` still passes

## Workflow follow-up

- Independent review of the merged change against these specs, then `openspec archive`.
