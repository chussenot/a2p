---
title: Provide resources with Terraform
description: Add capacity to the cluster by merging a change to terraform/platform/ in GitLab, allow a new kind of resource, use the pipeline template for another directory, and bump Terraform and its provider.
audience: contributors
---

# Provide resources with Terraform

A GitLab pipeline plans [`terraform/platform/`](../../terraform/platform/) on a merge
request and applies it once merged. For another kind of need, see
[which of the three ways to use](../explanation/providing-resources.md).

## Before the first change

The platform must be [running](run-platform.md#start). In a new cluster, push the
repository once:

```bash
git fetch origin
scripts/gitlab.sh push
BRANCH=main scripts/gitlab.sh pipeline
```

This applies `main`. Until an apply has succeeded, every plan fails at `terraform init`
([why](../explanation/decisions/0005-terraform-gitlab-ci.md#consequences)).

## Add capacity

1. On a branch from `main`, add an entry to the default of `capacity` in
   [`capacity.tf`](../../terraform/platform/capacity.tf):

   ```hcl
   default = {
     capacity-sandbox = { cpu = "500m", memory = "512Mi", pods = 5 }
     capacity-demo    = { cpu = "1", memory = "1Gi", pods = 10 }
   }
   ```

   The name becomes a namespace. It gets a quota with these figures and default requests
   for containers that state none.

2. Check the files, commit, and push the branch to GitLab:

   ```bash
   scripts/terraform_test.sh
   git commit -m "feat(platform): provide capacity-demo" -- terraform/platform/capacity.tf
   scripts/gitlab.sh push
   ```

3. In [GitLab](run-platform.md#use-gitlab), open a merge request from the branch to `main`
   in the project `root/a2p`.

4. Read the plan, `N` being the number of the merge request:

   ```bash
   BRANCH=refs/merge-requests/N/head scripts/gitlab.sh pipeline
   ```

   This prints the end of each job's log; the whole log is in GitLab. A new entry adds
   three resources and destroys none.

5. Merge the request in GitLab, without squashing. The pipeline of `main` applies it.
   On a conflict, rebase on your machine and push again: GitLab's own button makes
   other commits than those you will merge on GitHub, and the plan refuses a branch that has merges.

6. Check the result:

   ```bash
   BRANCH=main scripts/gitlab.sh pipeline
   kubectl get namespaces --selector app.kubernetes.io/managed-by=terraform
   kubectl -n capacity-demo describe resourcequota capacity
   ```

7. Merge the same commits on GitHub, with a pull request from the same branch. What is only in GitLab
   is lost with the cluster, unless you [saved it](run-platform.md#save-and-restore-gitlabs-main).

If you merge on GitHub only, nothing is applied until GitLab has the new `main`:
`git fetch origin`, then `scripts/gitlab.sh push`.

The files of [`terraform/platform/capacity/`](../../terraform/platform/capacity/) are
namespaces that agents requested while the server had no [offering](../reference/cli.md#offerings)
for them, one JSON file each: `NAME.json` makes `a2p-ns-NAME`, with its owner as an annotation.
`a2p serve` writes them in merge requests, which you read and merge like your own; do not edit
them by hand. A malformed file fails every plan, which names it. A namespace from an offering is
elsewhere, with [a state of its own](../reference/a2p-terraform.md).

## Change or remove capacity

Edit or delete the entry and merge it the same way. Deleting or renaming an entry destroys
its namespace **with everything in it**: look for `will be destroyed` in the plan.

## Add a kind of resource

1. In [`platform/gitlab-runner/access.yaml`](../../platform/gitlab-runner/access.yaml), add
   the kind to the ClusterRole `terraform-apply`. A plan reads through Kubernetes' `view`
   role: if that does not cover the kind, give `terraform-plan` the right to read it too.
   It does not cover Secrets, on purpose.
2. Send it to GitLab's `main`: Argo CD, not the pipeline,
   [applies it](run-platform.md#change-what-runs).
3. Add the resource to `terraform/platform/` and merge it as [above](#add-capacity).

Give each namespace the label `"app.kubernetes.io/managed-by" = "terraform"`:
`scripts/platform.sh down` finds it by that, and `scripts/terraform_test.sh` fails without
it. `down` does not remove what Terraform makes outside those namespaces.

A resource of another provider also needs that provider in the image and its version in
the image's tag; `scripts/terraform_test.sh` fails until it is changed for that.

## Use the template for another directory

In this repository:

1. Create the root module, for example `terraform/network/`, with a copy of `versions.tf`.
   Give its backend another `secret_suffix`, or it would share the state of
   `terraform/platform/`. It can use only the providers of `terraform/platform/`, at the
   same versions: those are the ones in the image.
2. Create its lock file with the commands of [Bump the provider](#bump-the-provider), on
   the new directory.
3. Include the template once more in [`.gitlab-ci.yml`](../../.gitlab-ci.yml), with the
   `image` the first include has:

   ```yaml
     - local: /templates/terraform.yml
       inputs: {directory: terraform/network, image: "a2p/terraform:VERSIONS", plan_tags: [terraform-plan], apply_tags: [terraform-apply]}
   ```

4. Merge it on GitHub, then `git fetch origin` and `scripts/gitlab.sh push`. This sends the pipeline to
   the branch `pipelines`, from where GitLab takes it: a `.gitlab-ci.yml` or a template that you change on
   another branch in GitLab has no effect. The apply that follows creates the state, without which every plan of the
   directory fails.

In another GitLab project, replace `local:` (not tested). Whoever starts a pipeline there needs to read `root/a2p`, and
the project needs runners of its own: those of `root/a2p` take no other jobs.

```yaml
include:
  - project: root/a2p
    ref: pipelines
    file: /templates/terraform.yml
    inputs:
      directory: terraform
```

The inputs are in the [reference](../reference/harness.md#gitlab-pipeline). Set
`apply_tags` to a runner reserved for protected branches.

## Bump Terraform

1. Change `terraform` in `mise.toml`, then run `mise lock` and `mise install`.
2. Write the new version in the image's tag in `.gitlab-ci.yml` and in the default image
   of [`templates/terraform.yml`](../../templates/terraform.yml). For a new minor version,
   also change `required_version` in
   [`versions.tf`](../../terraform/platform/versions.tf), and see that every version of the
   [root modules](../../terraform/modules/) accepts it: their image has the same Terraform.
3. [Check and load the image](#check-and-load-the-image).

## Bump the provider

1. Change the provider's version in `versions.tf`, then update the lock file:

   ```bash
   terraform -chdir=terraform/platform init -backend=false -upgrade
   terraform -chdir=terraform/platform providers lock -platform=linux_amd64 -platform=linux_arm64 -platform=darwin_arm64 -platform=darwin_amd64
   ```

2. Write the new version in the image's tag in `.gitlab-ci.yml`.
3. [Check and load the image](#check-and-load-the-image).

The root modules of requested Capacities have versions of their own: for them, [write the next one](write-a-root-module.md).

## Check and load the image

```bash
scripts/terraform_test.sh     # fails when the versions disagree
git commit ...
scripts/platform.sh up        # builds the image, loads it into the node, and sends GitHub's main
```

`scripts/gitlab.sh push` does the same for the commit that it sends, before `main` moves: a job cannot pull an image the node lacks.
