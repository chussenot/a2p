# Tasks

Each numbered section is one bead.

## 1. The chart of a cache (a2p-u45.1)

- [ ] 1.1 `platform/cache/`: namespace, Redis and Service as the spec says; `platform/a2p-caches/` and its Application, for which `scripts/platform.sh up` does not wait; `scripts/platform_test.sh` renders it with the smallest and largest memory and compares its image with Argo CD's

## 2. The kind `cache` (a2p-u45.2)

- [ ] 2.1 The kind in the registry, its file and its evidence; contract tests cover each scenario of `capacity-cache` and each row of the design's table, and `scripts/ucp_test.sh` its answers
- [ ] 2.2 The kind in `docs/reference/capacity-api.md` and the schemas; `mise run check-docs` and `docs-build` pass

## 3. End to end with Argo CD (a2p-u45.3)

- [ ] 3.1 `scripts/e2e.sh argocd` as in the design; it exits with 0 and prints the evidence, and the two other scenarios still pass

## Workflow follow-up

- Independent review of the merged change against these specs, then `openspec archive`.
