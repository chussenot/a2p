---
title: Run Argo CD, Crossplane and GitLab in the cluster
description: Install Argo CD, Crossplane and GitLab in the kind cluster from the files in platform/, change what runs there with a commit, use GitLab and push this repository to it, add an application, bump a version, and remove them.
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
its node, installs Argo CD, serves Crossplane's packages from a registry container
([why](../explanation/decisions/0004-crossplane-packages.md)), gives the GitLab provider
its token once GitLab answers, builds the image of the
[Terraform jobs](provide-resources-with-terraform.md) if the node lacks it, and waits until
every Application is synced and healthy, except the two that hold what agents requested:
`a2p-groups` ([`platform/a2p-groups/`](../../platform/a2p-groups/)) and `a2p-caches`
([`platform/a2p-caches/`](../../platform/a2p-caches/)).
Argo CD and Crossplane take about 45 seconds the first time, once the cluster runs;
GitLab takes about 3 minutes more for its first start, after 70 seconds to pull and
load its image in a new session. Adding the GitLab provider and the four groups to a
platform that already ran took 1 min 22 s; adding the runner, the Terraform image and one
apply, 1 min 6 s. Run `up` again after a restart of
the machine. Memory and disk used:
[Session machine](../reference/harness.md#session-machine).

```bash
scripts/platform.sh up --no-wait    # returns once Argo CD runs; the applications start after
```

The waiting and the token are then left to an `up` in the background, whose log is
`${TMPDIR:-/tmp}/a2p-checkout-<uid>/up.log`. If the provider has no token, look there.

The host pulls the images from Docker Hub, `quay.io`, `ghcr.io`, `public.ecr.aws` and
`xpkg.crossplane.io`, and Terraform's provider from `registry.terraform.io` and
`releases.hashicorp.com`: the environment's network policy must allow them.

To have every cloud session start with it, set the variable `A2P_KIND=platform` in the
session's environment (`A2P_KIND=up` starts the cluster alone). The session does not
wait for the applications: `scripts/platform.sh status` shows when GitLab is `Healthy`.

GitLab's image is then held twice, by Docker and by the node. Once it is loaded,
`docker image rm gitlab/gitlab-ce:TAG` frees 5 GB; `up` pulls it again if the cluster
is recreated.

## Change what runs

1. Edit a file under `platform/`, except `platform/argocd/` and `platform/root.yaml`
   (below). For a group, see [Add or remove a GitLab group](manage-gitlab-groups.md).
2. Commit it on the branch checked out in the main checkout.

Argo CD sees the commit within a minute and applies it. If it names a new image or
Crossplane package, run `scripts/platform.sh up`, which loads it. Nothing is pushed:
Argo CD reads the checkout itself. It does not see:

- a change that is not committed;
- a commit in another worktree, until its branch is merged into the main checkout's;
- anything while the main checkout is on a detached `HEAD`.

A change made with `kubectl` to something Argo CD installed is undone at once.

Argo CD does not manage itself: after a change to `platform/argocd/` or
`platform/root.yaml`, run `scripts/platform.sh up`, which applies them from the
checkout it is run in, committed or not.

## Add an application

Put its manifests, its `Namespace` included, in `platform/NAME/`, and add a file
`platform/apps/NAME.yaml`, modelled on [`gitlab.yaml`](../../platform/apps/gitlab.yaml): an Argo CD `Application`
named `NAME`, like its file (`up` waits for that name), whose `repoURL` is
`git://checkout.argocd.svc/a2p` and whose `path` is `platform/NAME`. Then:

```bash
git commit ...
scripts/platform.sh up            # loads its images, waits until it is synced and healthy
```

`up` loads the images named by the `image:` lines of the directory's `.yaml` files, as
it does for [GitLab](../../platform/gitlab/gitlab.yaml): pin each to a tag and give each
container `imagePullPolicy: IfNotPresent`, which `scripts/platform_test.sh` checks.

For a Helm chart, model the Application on
[`crossplane.yaml`](../../platform/apps/crossplane.yaml). `up` finds the
image of a chart only where a file outside `templates/` has it on an `image:` line, as
[`platform/cache/values.yaml`](../../platform/cache/values.yaml) does: load any other
yourself, again after the cluster is recreated, with `scripts/kind.sh load IMAGE...`.

## Use GitLab

GitLab answers in the cluster at `http://gitlab.gitlab.svc` (SSH on port 22). The
password of `root` is generated at the first start and kept for 24 hours:

```bash
kubectl -n gitlab exec deploy/gitlab -- grep Password: /etc/gitlab/initial_root_password
```

Later, set another: `kubectl -n gitlab exec -it deploy/gitlab -- gitlab-rake "gitlab:password:reset[root]"`.

From the machine itself, GitLab answers at the address `scripts/gitlab.sh url` prints,
the node's port 30080, and `scripts/gitlab.sh token` makes a token for its API
([below](#push-this-repository-to-gitlab)). For the web interface, where a browser can
reach the machine, forward a port and open `http://localhost:8929`:

```bash
kubectl -n gitlab port-forward svc/gitlab 8929:80     # keeps running
```

GitLab's settings are the `GITLAB_OMNIBUS_CONFIG` lines of
[`platform/gitlab/gitlab.yaml`](../../platform/gitlab/gitlab.yaml): commit a change and
GitLab restarts with it. What it lacks is [below](#what-does-not-work-in-a-cloud-session);
why it is one container is in
[ADR-0003](../explanation/decisions/0003-gitlab-single-container.md).

## Push this repository to GitLab

```bash
scripts/gitlab.sh push        # or: mise run gitlab -- push
```

It makes an administrator token of `root`, creates the private project `root/a2p`,
adds the remote `gitlab`, and pushes `main` (as `origin` has it), the current branch
and the tags: 40 seconds the first time, under a second after. GitHub stays `origin`, and
is where this repository's pull requests are merged; nothing carries a merge there over to
GitLab but the next `git fetch origin` and `scripts/gitlab.sh push`.

It also sets the project to fast-forward merges without squashing, so that GitLab adds no
commit of its own and the author of a request is kept. When GitLab's `main` has commits
GitHub's lacks, `push` pushes nothing and says so: `scripts/gitlab.sh pull` and a pull request
[bring them to GitHub](run-the-server.md#bring-accepted-requests-to-github). A push of `main` that changes `terraform/platform/`, the pipeline or
its template [applies Terraform](provide-resources-with-terraform.md).

From then on:

```bash
git push gitlab HEAD
git fetch gitlab
scripts/gitlab.sh pipeline                  # the last pipeline, its jobs, the end of their logs
BRANCH=main scripts/gitlab.sh pipeline      # the last one of a branch
```

For a merge request, `BRANCH` is `refs/merge-requests/N/head`.

The token is kept in `~/.config/a2p/gitlab-token`, readable by you alone, for 30 days;
git reads it from there at each use, so it is in no URL and not in the repository.
`scripts/gitlab.sh token` makes it without pushing. For the API:

```bash
curl --noproxy '*' -H "PRIVATE-TOKEN: $(cat ~/.config/a2p/gitlab-token)" "$(scripts/gitlab.sh url)/api/v4/projects"
```

`scripts/gitlab.sh url` is GitLab's address from the machine, the node's port 30080,
which needs no port-forward. A new cluster has an empty GitLab: run
`scripts/gitlab.sh push` again, once `scripts/platform.sh status` shows GitLab `Healthy`.

## Renew the GitLab token

Crossplane's provider uses the token of `~/.config/a2p/gitlab-token`, copied into the
Secret `crossplane-system/gitlab-token`. After 30 days it expires; make a new one and update the
Secret with:

```bash
scripts/gitlab.sh secret      # or: mise run gitlab -- secret
```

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
- **GitLab's runner.** Keep it at GitLab's version. In
  `platform/gitlab-runner/deployment.yaml`, change the tag of `image:` and of the two
  `helper_image`.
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

- **Crossplane's provider for GitLab.** Change the tag of `package:` in
  `platform/gitlab-provider/provider.yaml`.
- **Terraform and its provider.** See
  [Provide resources with Terraform](provide-resources-with-terraform.md#bump-terraform).
- **The registry.** Change `registry_image` in `scripts/platform.sh`, and remove the
  running container, which `up` would otherwise keep: `docker rm --force a2p-registry`.
- **Redis**, for the caches of agents. It is Argo CD's: when `scripts/platform_test.sh` says so
  after a bump of Argo CD, change `image:` in `platform/cache/values.yaml`.

Then run `scripts/platform_test.sh`, which says what a new release needs in
`platform/argocd/pull-policy.yaml`, commit, and run `scripts/platform.sh up`.

## Remove

```bash
scripts/platform.sh down      # Argo CD, Crossplane, GitLab and its data, Terraform's namespaces; the cluster stays
```

The namespaces labelled `app.kubernetes.io/managed-by=terraform` go first, with everything
in them: no pipeline destroys them. Then the caches agents requested, the runner and the
groups go, while the provider and GitLab still answer. An `up --no-wait` still at work in the background is stopped.

Removing everything took 2 min 36 s, and the next `up` 7 min 23 s while other checks ran
on the machine. That GitLab is new and empty: run `scripts/gitlab.sh push` to have the
repository in it again.

It also removes the registry container. `scripts/kind.sh down` alone does not: run
`scripts/platform.sh down` first, or `docker rm --force a2p-registry` after.

## What does not work in a cloud session

Crossplane cannot download a package: a pod has no outbound network. It installs only
those `scripts/platform.sh up` serves, which are the ones a `package:` line under
`platform/` names, pinned as `xpkg.crossplane.io/NAME:vX.Y.Z`. No function is installed,
so a `Composition`, which needs one, does not work yet.

GitLab cannot reach the internet either: no import from a URL, no mirroring, no
outgoing webhook or e-mail. It has no container registry, Pages or agent server for
Kubernetes.

Its runner takes only jobs tagged `terraform-plan` or `terraform-apply`: any other job stays
pending. A job has no outbound network either, and its image must be loaded into the node.
On an arm64 machine, name the arm64 helper image in
`platform/gitlab-runner/deployment.yaml` first.
