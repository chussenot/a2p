# Proposal

## Why

A cache that was released can stay in the cluster without anybody to own it, and its name stays `name_unavailable` for ever. Seen once, in
the end-to-end run of 2026-12-25: Argo CD compared the cache with `main` in the second in which it also deleted its Application, took
what was already deleted for a change made by hand, and tried to repair it until the namespace could be made again. Then it removed the Application without
looking at the cluster once more. The code of Argo CD 3.6.7, the newest release, and of its `master` allows it.

## What Changes

The API server refuses the namespace of a cache whose Application is being deleted, by a `ValidatingAdmissionPolicy` in `platform/a2p/`.

## Capabilities

### Modified Capabilities

- `capacity-cache`: a release is not undone.

## Alternatives not kept

- **No retry, or no self-healing, for a cache.** A sync that fails for another reason, or a change by hand, would then stay.
- **The namespace in the file of the request, beside the Application**, so that `a2p-caches` removes both. Another format for files that exist already.
- **Spreading Argo CD's comparisons over time.** It makes the case rarer.

## Impact

`platform/a2p/caches.yaml`; the scenario `argocd` of `scripts/e2e.py` provokes the case. When it happens, the release ends only once Argo CD has given up
its retries, after a little more than 5 minutes. It happened by itself in two of the first runs, so it is not rare.
