# Tasks

Each numbered section is one bead. "Proof" is the command that must succeed before the bead closes.

## 1. GitLab's main and the read-only credential (a2p-yxe.1)

- [x] 1.1 `scripts/gitlab.sh push` with the three cases of the design, the images first, and the refusal to fill an empty project; `backup FILE`; `pull` removed
- [x] 1.2 `scripts/gitlab.sh argocd`: deploy token, Secret, check through Argo CD, removal of the former, or the former put back
- [x] 1.3 `scripts/gitlab_test.sh` covers fast-forward, nothing to do, merge, conflict, moved meanwhile, and that no command line has a token
- Proof: `scripts/gitlab_test.sh`, `mise run lint-scripts`

## 2. Bootstrap from GitLab (a2p-yxe.2)

- [x] 2.1 `platform/root.yaml` and `platform/apps/*.yaml` read GitLab's `main`; so does `CacheSource`, and the message of `delivery.go` names no command
- [x] 2.2 `scripts/platform.sh up` in the order of the design, also with `--no-wait`; `repair-gitlab`; GitLab's volume out of Argo CD's reach and saved by `down`; `status` with the expiry and old comparisons; the former platform migrated
- [x] 2.3 The daemon, its Service, EndpointSlice, link and process are gone from `up` and `down`
- [x] 2.4 `scripts/platform_test.sh` requires the new source, and runs `up` and `down` against stand-ins
- Proof: `scripts/platform_test.sh`, `mise run test`, `scripts/platform.sh up` on the running platform, then all Applications `Synced` from GitLab

## 3. End to end from GitLab (a2p-yxe.3)

- [x] 3.1 The harness of `scripts/e2e.py` registers the project of the run with Argo CD and puts the first one back; no scenario pulls, serves a checkout or applies a requested resource by hand
- [x] 3.2 `scripts/e2e.sh gitops`: a cache requested through a2p, merged, ready, changed, released and pruned with nothing run in the checkout; delay of a merge, two merges at once, change by hand, last cache removed, GitLab stopped beyond the grace period, token revoked, token rotated, GitLab's Application deleted, GitLab broken by a commit and repaired
- [x] 3.3 From an empty cluster: `down`, deletion of the cluster, `up`, a request; and GitLab without its volume, refused then filled from the backup
- Proof: `scripts/e2e.sh gitops`, `scripts/e2e.sh crossplane argocd`, `scripts/e2e.sh rebuild`, each exit 0

## 4. Documentation (a2p-yxe.4)

- [x] 4.1 The pages of the design; ADR-0002 marked as partly superseded; `CLAUDE.md` says what the cluster runs
- Proof: `mise run check-docs`, `mise run docs-build`, and no page names `gitlab.sh pull` or the daemon except ADR-0002 and ADR-0009

## Workflow follow-up

- a2p-yxe.5: independent review of the merged change, then `openspec archive`, which also retires `checkout-delivery` (`retire_capabilities`).
