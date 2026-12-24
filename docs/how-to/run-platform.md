---
title: Run Argo CD and Crossplane in the cluster
description: Install Argo CD and Crossplane in the kind cluster from the files in platform/, change what runs there with a commit, add an application, bump a version, and remove them.
audience: contributors
---

# Run Argo CD and Crossplane in the cluster

Everything installed is in [`platform/`](../../platform/). Argo CD is applied from
there, then installs the rest from the local checkout
([why](../explanation/decisions/0002-local-platform.md)).

## Start

```bash
scripts/platform.sh up        # or: mise run platform -- up
scripts/platform.sh status
```

`up` starts the [kind cluster](run-containers.md) if needed, loads the images into
its node, installs Argo CD, and waits until every Application is synced and healthy:
about 45 seconds the first time, once the cluster runs, and 7 when everything runs.
Run it again after a restart of the machine.

The host pulls the images from `quay.io`, `ghcr.io`, `public.ecr.aws` and
`xpkg.crossplane.io`: the environment's network policy must allow them.

To have every cloud session start with it, set the variable `A2P_KIND=platform` in the
session's environment (`A2P_KIND=up` starts the cluster alone).

## Change what runs

1. Edit a file under `platform/apps/` or `platform/crossplane/`.
2. Commit it on the branch checked out in the main checkout.

Argo CD sees the commit within a minute and applies it. Nothing is pushed: Argo CD
reads the checkout itself. It does not see:

- a change that is not committed;
- a commit in another worktree, until its branch is merged into the main checkout's;
- anything while the main checkout is on a detached `HEAD`.

A change made with `kubectl` to something Argo CD installed is undone at once.

Argo CD does not manage itself: after a change to `platform/argocd/` or
`platform/root.yaml`, run `scripts/platform.sh up`, which applies them from the
checkout it is run in, committed or not.

## Add an application

Add a file `platform/apps/NAME.yaml`, modelled on
[`crossplane.yaml`](../../platform/apps/crossplane.yaml): an Argo CD `Application`
named `NAME`, like its file (`up` waits for that name), whose `repoURL` is
`git://checkout.argocd.svc/a2p` and whose `path` is a directory of this repository
holding manifests or a Helm chart. Then:

```bash
scripts/kind.sh load IMAGE...     # every image its pods use: a pod cannot pull
git commit ...
scripts/platform.sh up            # waits until it is synced and healthy
```

`up` loads only the images of Argo CD and Crossplane: load the application's own again
after the cluster is recreated.

## Look at Argo CD

```bash
kubectl -n argocd get applications
kubectl -n argocd get application crossplane -o jsonpath='{.status.conditions}'   # why it is not synced
```

For the web interface, where a browser can reach the machine:

```bash
kubectl -n argocd port-forward svc/argocd-server 8080:443     # keeps running
```

Open `https://localhost:8080`. The user is `admin`; the password, from another terminal:

```bash
kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d
```

## Bump Argo CD or Crossplane

`mise run outdated` lists a newer release of either.

- **Argo CD.** Replace `platform/argocd/install.yaml` with the release's file:

  ```bash
  curl -fsSL -o platform/argocd/install.yaml \
    https://raw.githubusercontent.com/argoproj/argo-cd/vX.Y.Z/manifests/install.yaml
  ```

- **Crossplane.** Replace `platform/crossplane/` with the chart:

  ```bash
  rm -rf platform/crossplane
  curl -fsSL https://charts.crossplane.io/stable/crossplane-X.Y.Z.tgz | tar -xz -C platform
  ```

Then run `scripts/platform_test.sh`, which says what a new release needs in
`platform/argocd/pull-policy.yaml`, commit, and run `scripts/platform.sh up`.

## Remove

```bash
scripts/platform.sh down      # Argo CD, Crossplane and their CRDs; the cluster stays
```

## What does not work in a cloud session

Crossplane cannot install a provider, a function or a configuration: it downloads
them itself, and a pod has no outbound network. Its own APIs work (for example a
`CompositeResourceDefinition`); a `Composition` needs a function.
