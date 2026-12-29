---
title: Run Argo CD, Crossplane and GitLab in the cluster
description: Install Argo CD, Crossplane and GitLab in the kind cluster, change what runs there by sending a commit to its GitLab, renew the tokens, recover GitLab, add an application, bump a version, and remove them.
audience: contributors
---

# Run Argo CD, Crossplane and GitLab in the cluster

Everything installed is in [`platform/`](../../platform/). Argo CD and the first GitLab are applied
from there. Argo CD then reads the project `root/a2p` of that GitLab, and installs what its `main`
says, GitLab included ([why](../explanation/decisions/0009-gitlab-gitops-source.md)).

## Start

```bash
scripts/platform.sh up        # or: mise run platform -- up
scripts/platform.sh status
```

In order, `up`:

1. starts the [kind cluster](run-containers.md) if needed, and loads into its node the images,
   the [images of the Terraform jobs](../reference/harness.md#gitlab-pipeline) and the image of the
   attachments' jobs it lacks, as a node cannot
   download; serves Crossplane's packages from a registry container
   ([why](../explanation/decisions/0004-crossplane-packages.md));
2. installs Argo CD, and GitLab when there is none; waits until GitLab answers; makes the namespace and the
   superuser's password of [a2p's database](run-the-database.md), which Argo CD must not own;
3. [sends this repository to GitLab](#send-this-repository-to-gitlab);
4. gives Argo CD a token that can only read that project;
5. applies [`platform/root.yaml`](../../platform/root.yaml), from which Argo CD installs the rest;
6. gives Crossplane's provider its token, and waits until every Application is synced and healthy,
   except the ten that hold what agents requested: `a2p-groups`
   ([`platform/a2p-groups/`](../../platform/a2p-groups/)), `a2p-caches`
   ([`platform/a2p-caches/`](../../platform/a2p-caches/)), `a2p-redis`
   ([`platform/a2p-redis/`](../../platform/a2p-redis/)), `a2p-postgresql`
   ([`platform/a2p-postgresql/`](../../platform/a2p-postgresql/)), `a2p-mysql`
   ([`platform/a2p-mysql/`](../../platform/a2p-mysql/)), `a2p-rabbitmq`
   ([`platform/a2p-rabbitmq/`](../../platform/a2p-rabbitmq/)), `a2p-kafka`
   ([`platform/a2p-kafka/`](../../platform/a2p-kafka/)), `a2p-attachments`
   ([`platform/a2p-attachments/`](../../platform/a2p-attachments/)), and one for each
   [placement](offer-a-plan.md#prepare-a-placement): `a2p-placement-local`
   ([`capacity/argocd/local/`](../../capacity/argocd/local/)) and `a2p-placement-local-b`
   ([`capacity/argocd/local-b/`](../../capacity/argocd/local-b/)).

GitLab takes about 3 minutes for its first start, after 70 seconds to pull and load its image in a
new session. On a platform that already runs, `up` takes about 10 seconds: it sends what is new and waits until it is
applied. Run it again after a restart of the machine. Memory and disk used:
[Session machine](../reference/harness.md#session-machine).

```bash
scripts/platform.sh up --no-wait    # returns once Argo CD runs
```

The rest is then left to an `up` in the background, whose log is `~/.local/state/a2p/platform.log`.
If it fails, `scripts/platform.sh status` ends with a line that says so.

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

Argo CD installs GitLab's `main`: GitHub's `main`, plus what agents requested and you merged there.

1. Edit a file under `platform/`, except `platform/argocd/` and `platform/root.yaml`
   (below). For a group, see [Add or remove a GitLab group](manage-gitlab-groups.md).
2. Merge it on GitHub, then send it:

   ```bash
   git fetch origin
   scripts/gitlab.sh push
   ```

Argo CD looks for a new commit every 30 seconds and applies it. A change made with `kubectl` to
something Argo CD installed is undone at once.

To try a commit before it is merged on GitHub:

```bash
GITLAB_MAIN=HEAD scripts/gitlab.sh push
```

It is then on the platform for good, like any other: the way back is a commit that reverts it, sent the same way.

Argo CD does not manage itself: after a change to `platform/argocd/` or
`platform/root.yaml`, run `scripts/platform.sh up`, which applies them from the
checkout it is run in, committed or not.

## Add an application

Put its manifests, its `Namespace` included, in `platform/NAME/`, and add a file
`platform/apps/NAME.yaml`, modelled on [`gitlab.yaml`](../../platform/apps/gitlab.yaml): an Argo CD `Application`
named `NAME`, like its file (`up` waits for that name), whose `repoURL` is
`http://gitlab.gitlab.svc/root/a2p.git`, whose `targetRevision` is `main` and whose `path` is
`platform/NAME`. Then [send it](#change-what-runs); `scripts/platform.sh up` waits until it is healthy.

`push` and `up` load the images named by the `image:` lines of the directory's `.yaml` files, as
it does for [GitLab](../../platform/gitlab/gitlab.yaml): pin each to a tag and give each
container `imagePullPolicy: IfNotPresent`, which `scripts/platform_test.sh` checks.

For a Helm chart, model the Application on
[`crossplane.yaml`](../../platform/apps/crossplane.yaml). They find the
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
([below](#send-this-repository-to-gitlab)). For the web interface, where a browser can
reach the machine, forward a port and open `http://localhost:8929`:

```bash
kubectl -n gitlab port-forward svc/gitlab 8929:80     # keeps running
```

GitLab's settings are the `GITLAB_OMNIBUS_CONFIG` lines of
[`platform/gitlab/gitlab.yaml`](../../platform/gitlab/gitlab.yaml): [send a change](#change-what-runs) and
GitLab restarts with it. What it lacks is [below](#what-does-not-work-in-a-cloud-session);
why it is one container is in
[ADR-0003](../explanation/decisions/0003-gitlab-single-container.md).

## Send this repository to GitLab

`up` does it; so does, at any time:

```bash
scripts/gitlab.sh push        # or: mise run gitlab -- push
```

It makes an administrator token of `root` and the private project `root/a2p` if they are missing. It sends the current branch, GitHub's `main`
(as `origin` has it: `git fetch origin` first) and, to the branch `pipelines`, the pipeline of what `main` becomes and [a2p itself](run-a2p-in-the-cluster.md). GitHub
stays `origin`, and is where this repository's pull requests are merged.

- GitLab's `main` keeps what it has of its own: when both sides moved, `push` makes a merge commit in GitLab.
  Nothing goes back to GitHub, and your work tree is not touched.
- If somebody merges in GitLab meanwhile, `main` does not move and `push` says so: run it again.
- If only your branch is refused, because it was rewritten, `main` is sent all the same, with a warning.
- On a conflict it sends nothing and names the files. Merge `gitlab/main` into a branch, resolve it, and send
  that branch with `GITLAB_MAIN=BRANCH scripts/gitlab.sh push`.
- Images and packages that the commit needs are loaded before `main` moves.
- Tags are not sent, and nobody can make one in `root/a2p`: it could have the name of a branch.
- The pipeline is what the branch `pipelines` has, so a change of `.gitlab-ci.yml` or of `templates/` counts only once it is on `main` and this
  command has sent it. When GitLab cannot read it, `main` does not move.
- The runners of `root/a2p`, the daily schedule and the [settings of the project](../reference/harness.md#gitlab-pipeline) are set again. After somebody
  changed them in GitLab, `scripts/gitlab.sh project` does this alone.
- The project merges with a merge commit and without squashing: the author of a request is kept, and what a branch removed and put back on its way
  [releases nothing](../explanation/decisions/0020-terraform-per-capacity.md).
- It merges nothing whose pipeline did not succeed. To merge a request all the same, change the file on `main` instead.

A push of `main` that changes `terraform/platform/`, the pipeline or
its template [applies that directory](provide-resources-with-terraform.md). One that changes a file in `capacity/terraform/local/`
[applies those namespaces](../reference/a2p-terraform.md#jobs).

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
which needs no port-forward.

## Renew the tokens

**Argo CD** reads GitLab with a deploy token of the project, limited to `read_repository`, for 90 days. It is in the
Secret `argocd/a2p-repository` and nowhere else. `scripts/platform.sh status` says when it ends, and `up` replaces it in its
last 30 days, or when GitLab no longer accepts it. To replace it now:

```bash
scripts/gitlab.sh argocd
```

The new one is tried from Argo CD before it takes the place of the former, which is then deleted.

**Crossplane's provider** uses the token of `~/.config/a2p/gitlab-token`, copied into the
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

## When something is wrong

`scripts/platform.sh status` ends with a line `WRONG:` for each Application that Argo CD could not compare, or has not for
5 minutes. Look there first: when Argo CD can no longer read GitLab it goes on saying `Synced` for about 3 minutes. Meanwhile nothing
is removed from the cluster.

| What happened | What to do |
|---|---|
| Argo CD's token was revoked or has ended | `scripts/gitlab.sh argocd` |
| GitLab is stopped or restarts | Nothing: Argo CD goes on by itself |
| The Application or the Deployment of GitLab was deleted | `scripts/platform.sh up`. The volume is still there: no commit can remove it |
| A commit broke GitLab | [Repair it](#repair-a-gitlab-that-a-commit-broke) |
| GitLab lost its volume | [Fill the new one from a backup](#save-and-restore-gitlabs-main) |
| Jobs stay pending: the runners were deleted in GitLab, or their Secret in the cluster | `scripts/gitlab.sh project` |

### Repair a GitLab that a commit broke

Argo CD reads the correction from GitLab, which does not answer. From a checkout whose `platform/gitlab/` is right:

```bash
scripts/platform.sh repair-gitlab     # stops Argo CD and applies platform/gitlab/ of the checkout
scripts/gitlab.sh push                # sends the correction, once GitHub's main has it (below)
scripts/platform.sh repair-gitlab     # GitLab's main has the same files: starts Argo CD again
```

If the bad commit was made in GitLab and is not on GitHub, `push` has nothing to correct it with: revert it in GitLab,
which answers again, instead of the second command. Until the last command, `up` refuses to run, since it would start
Argo CD again.

### Save and restore GitLab's main

What agents requested is in GitLab's `main` and nowhere else. `scripts/platform.sh down` saves it in
`~/.local/state/a2p/`; at any other time:

```bash
scripts/gitlab.sh backup main.bundle
```

If GitLab lost its volume, `scripts/platform.sh up` starts an empty one, then refuses to fill it from GitHub while a requested
resource lives, since Argo CD and Terraform would destroy what `main` lacks. Send the backup, then run `up` again:

```bash
GITLAB_MAIN=main.bundle scripts/gitlab.sh push
scripts/platform.sh up
```

The groups and the runners are made again. What people put in GitLab by hand is not: projects, members, issues, merge requests.

If the backup is older than a request, `push` names the files it lacks. Either send a commit that adds them on top of the backup, or give up those
resources with `scripts/gitlab.sh push --accept-removal`. It looks in this cluster only, and does not name what [another one](add-a-cluster.md) has. Users, merge requests and their comments are not in the backup.

### A GitLab that was restored to an earlier time

Argo CD removes what `main` does not have, with its data, also from an account of AWS or a project of Google Cloud. So before a GitLab with an older `main` answers under the address of the former one:

1. Stop Argo CD, in [each cluster](add-a-cluster.md) that reads this GitLab:

   ```bash
   kubectl --context kind-a2p -n argocd scale statefulset argocd-application-controller --replicas=0
   ```

2. Restore GitLab, and name what its `main` lacks of what lives in the cluster:

   ```bash
   scripts/gitlab.sh missing     # capacity/crossplane-aws/aws-dev-eu/object-storage/stems.json
   ```

3. Commit these files to `main`. The cluster has those of Argo CD's Applications, here of `a2p-os-stems`:

   ```bash
   kubectl --context kind-a2p -n argocd get application a2p-os-stems -o json |
     jq '.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"] | fromjson | del(.metadata.annotations["argocd.argoproj.io/tracking-id"])'
   ```

   For another cluster, compare by hand: `missing` looks in this one only.

4. When `missing` prints nothing, start Argo CD again: the same command as in step 1, with `--replicas=1`.

What was released since comes back with the older `main`: a service or a cache empty. In a cloud, Crossplane's jobs refuse it, because it has ended.
[Tell a2p](run-the-database.md#after-gitlab-was-made-again) that GitLab was restored.

## Bump Argo CD, Crossplane or GitLab

`mise run outdated` lists a newer release of each.

- **GitLab.** Change the tag of `image:` in `platform/gitlab/gitlab.yaml`. GitLab
  upgrades its own data when it starts, along its supported upgrade path only. Unless
  you need that data, run `scripts/platform.sh down` before you send it, then `up`: GitLab then
  starts empty. If the new version does not start, [repair it](#repair-a-gitlab-that-a-commit-broke).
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
- **Crossplane's providers for AWS and Google Cloud.** See [Upgrade the providers](make-with-crossplane-on-aws.md#upgrade-the-providers) and [Upgrade the provider](make-with-crossplane-on-gcp.md#upgrade-the-provider).
- **PostgreSQL.** See [Bump PostgreSQL](run-the-database.md#bump-postgresql). The postgresql of agents have a
  tag of their own, `image:` in `platform/postgresql/values.yaml`: a minor version replaces their pods, and a
  major one does not start on their data.
- **The mysql, the rabbitmq and the kafka of agents.** Change the tag of `image:` in `platform/mysql/values.yaml`,
  `platform/rabbitmq/values.yaml` or `platform/kafka/values.yaml`. It replaces their pods, and the new version must be able
  to start on the data of the former.
- **Terraform and its provider.** See
  [Provide resources with Terraform](provide-resources-with-terraform.md#bump-terraform).
- **The registry.** Change `registry_image` in `scripts/platform.sh`, and remove the
  running container, which `up` would otherwise keep: `docker rm --force a2p-registry`.
- **Redis**, for the caches and the redis of agents. It is Argo CD's: when `scripts/platform_test.sh` says so
  after a bump of Argo CD, change `image:` in `platform/cache/values.yaml` and in `platform/redis/values.yaml`.
- **The image of the attachments' jobs**, `a2p/attach:ALPINE-kubectl-KUBECTL`, which `up` and `push` build from
  [`platform/attach-image/`](../../platform/attach-image/) with the `kubectl` of this machine. Change the tag of
  `image:` in `platform/attachment/values.yaml`: its first part for another Alpine, its last part when
  `scripts/platform_test.sh` says so after a bump of `kubectl` in `mise.toml`.

Then run `scripts/platform_test.sh`, which says what a new release needs in
`platform/argocd/pull-policy.yaml`, [send the commit](#change-what-runs), and run `scripts/platform.sh up`.

## Remove

```bash
scripts/platform.sh down      # saves GitLab's main and the database, then removes Argo CD, Crossplane, GitLab, the database, Terraform's namespaces; the cluster stays
```

The namespaces labelled `app.kubernetes.io/managed-by=terraform` go first, with everything
in them: no pipeline destroys them. Then the attachments agents requested go, each with a job that drops its
user in its service; after three minutes, `down` names those that are left and removes them without that job, as their
services go next. Then what was made from [offerings](offer-a-plan.md), the kafka, the rabbitmq, the mysql, the postgresql, the redis and the caches agents requested, the runner and the
groups go, while the provider and GitLab still answer. An `up --no-wait` still at work in the background is stopped.

Removing everything took 2 min 36 s, and the next `up` 7 min 23 s while other checks ran
on the machine. That GitLab is new, and has GitHub's `main`. To have the former requests again,
start it from the backup:

```bash
GITLAB_MAIN=~/.local/state/a2p/gitlab-main-TIME.bundle scripts/platform.sh up
```

[Restore the database](run-the-database.md#back-up-and-restore) the same way.

`down` stops when it cannot save, for example because GitLab does not run; `--no-backup` goes on without.

`down` also removes the registry container. `scripts/kind.sh down` alone does not: run
`scripts/platform.sh down` first, or `docker rm --force a2p-registry` after.

## What does not work in a cloud session

Crossplane cannot download a package: a pod has no outbound network. It installs only
those `scripts/platform.sh up` serves, which are the ones a `package:` line under
`platform/` names, pinned as `xpkg.crossplane.io/NAME:vX.Y.Z`. No function is installed,
so a `Composition`, which needs one, does not work yet.

GitLab cannot reach the internet either: no import from a URL, no mirroring, no
outgoing webhook or e-mail. It has no container registry, Pages or agent server for
Kubernetes.

Its runners take only jobs of `root/a2p` tagged `terraform-plan` or `terraform-apply`: any other job stays
pending. A job has no outbound network either, and its image must be loaded into the node.
On an arm64 machine, name the arm64 helper image in
`platform/gitlab-runner/deployment.yaml` first.
