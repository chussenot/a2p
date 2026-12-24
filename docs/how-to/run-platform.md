---
title: Run Argo CD, Crossplane and GitLab in the cluster
description: Install Argo CD, Crossplane and GitLab in the kind cluster from the files in platform/, change what runs there with a commit, use GitLab, add an application, bump a version, and remove them.
audience: contributors
---

# Run Argo CD, Crossplane and GitLab in the cluster

Everything installed is in [`platform/`](../../platform/). Argo CD is applied from
there, then installs the rest from the local checkout
([why](../explanation/decisions/0002-local-platform.md)).

## Start

```bash
scripts/platform.sh up        # or: mise run platform -- up
scripts/platform.sh status
```

`up` starts the [kind cluster](run-containers.md) if needed, loads the images into
its node, installs Argo CD, and waits until every Application is synced and healthy.
Argo CD and Crossplane take about 45 seconds the first time, once the cluster runs;
GitLab takes about 3 minutes more for its first start, after 70 seconds to pull and
load its image in a new session. When everything runs, `up` takes 6 seconds. Run it
again after a restart of the machine. Memory and disk used:
[Session machine](../reference/harness.md#session-machine).

```bash
scripts/platform.sh up --no-wait    # returns once Argo CD runs; the applications start after
```

The host pulls the images from Docker Hub, `quay.io`, `ghcr.io`, `public.ecr.aws` and
`xpkg.crossplane.io`: the environment's network policy must allow them.

To have every cloud session start with it, set the variable `A2P_KIND=platform` in the
session's environment (`A2P_KIND=up` starts the cluster alone). The session does not
wait for the applications: `scripts/platform.sh status` shows when GitLab is `Healthy`.

GitLab's image is then held twice, by Docker and by the node. Once it is loaded,
`docker image rm gitlab/gitlab-ce:TAG` frees 5 GB; `up` pulls it again if the cluster
is recreated.

## Change what runs

1. Edit a file under `platform/apps/`, `platform/crossplane/` or `platform/gitlab/`.
2. Commit it on the branch checked out in the main checkout.

Argo CD sees the commit within a minute and applies it. If it names a new image, run
`scripts/platform.sh up`, which loads it. Nothing is pushed: Argo CD reads the checkout
itself. It does not see:

- a change that is not committed;
- a commit in another worktree, until its branch is merged into the main checkout's;
- anything while the main checkout is on a detached `HEAD`.

A change made with `kubectl` to something Argo CD installed is undone at once.

Argo CD does not manage itself: after a change to `platform/argocd/` or
`platform/root.yaml`, run `scripts/platform.sh up`, which applies them from the
checkout it is run in, committed or not.

## Add an application

Put its manifests, its `Namespace` included, in `platform/NAME/`, and add a file
`platform/apps/NAME.yaml`,
modelled on [`gitlab.yaml`](../../platform/apps/gitlab.yaml): an Argo CD `Application`
named `NAME`, like its file (`up` waits for that name), whose `repoURL` is
`git://checkout.argocd.svc/a2p` and whose `path` is `platform/NAME`. Then:

```bash
git commit ...
scripts/platform.sh up            # loads its images, waits until it is synced and healthy
```

`up` loads the images named by the `image:` lines of the directory's `.yaml` files, as
it does for [GitLab](../../platform/gitlab/gitlab.yaml): pin each to a tag and give each
container `imagePullPolicy: IfNotPresent`, which `scripts/platform_test.sh` checks.
Write `image:` on a line of its own, not after the `-` of the list: `up` does not see
`- image: ...`.

For a Helm chart, model the Application on
[`crossplane.yaml`](../../platform/apps/crossplane.yaml), and exclude the chart's
directory where `platform/crossplane/` is excluded, in `scripts/platform.sh` and
`scripts/platform_test.sh`: the `image:` lines of its templates are not image names, and
both fail on them. Load its images yourself, again after the cluster is recreated:
`scripts/kind.sh load IMAGE...`.

## Use GitLab

GitLab answers in the cluster at `http://gitlab.gitlab.svc` (SSH on port 22). The
password of `root` is generated at the first start and kept for 24 hours:

```bash
kubectl -n gitlab exec deploy/gitlab -- grep Password: /etc/gitlab/initial_root_password
```

Later, set another: `kubectl -n gitlab exec -it deploy/gitlab -- gitlab-rake "gitlab:password:reset[root]"`.

From the machine itself, forward a port, then use the API or, where a browser can
reach the machine, the web interface at `http://localhost:8929`:

```bash
kubectl -n gitlab port-forward svc/gitlab 8929:80     # keeps running
```

From another terminal, create a token for the API, valid 30 days:

```bash
kubectl -n gitlab exec deploy/gitlab -- gitlab-rails runner \
  'puts User.find_by_username("root").personal_access_tokens.create!(name: "local", scopes: [:api], expires_at: 30.days.from_now).token'
curl -s http://localhost:8929/api/v4/version -H "PRIVATE-TOKEN: ..."    # the token printed above
```

GitLab's settings are the `GITLAB_OMNIBUS_CONFIG` lines of
[`platform/gitlab/gitlab.yaml`](../../platform/gitlab/gitlab.yaml): commit a change and
GitLab restarts with it. What it lacks is [below](#what-does-not-work-in-a-cloud-session);
why it is one container is in
[ADR-0003](../explanation/decisions/0003-gitlab-single-container.md).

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

## Bump Argo CD, Crossplane or GitLab

`mise run outdated` lists a newer release of each.

- **GitLab.** Change the tag of `image:` in `platform/gitlab/gitlab.yaml`. GitLab
  upgrades its own data when it starts, along its supported upgrade path only. Unless
  you need that data, run `scripts/platform.sh down` before you commit: GitLab then
  starts empty.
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
scripts/platform.sh down      # Argo CD, Crossplane, GitLab and its data; the cluster stays
```

## What does not work in a cloud session

Crossplane cannot install a provider, a function or a configuration: it downloads
them itself, and a pod has no outbound network. Its own APIs work (for example a
`CompositeResourceDefinition`); a `Composition` needs a function.

GitLab cannot reach the internet either: no import from a URL, no mirroring, no
outgoing webhook or e-mail. It has no runner, so a pipeline stays pending, and no
container registry, Pages or agent server for Kubernetes.
