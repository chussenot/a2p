---
title: Write a root module
description: Write the next version of the Terraform that makes a requested namespace, check it, send it to the cluster and offer it.
audience: contributors, maintainers
---

# Write a root module

A namespace that an [offering](../reference/cli.md#offerings) made comes from a root module in
[`terraform/modules/`](../../terraform/modules/). A version that is in use never changes: an improvement is the next version.
What each file must have is in the [reference](../reference/a2p-terraform.md#root-module).

This page gives containers a greater default limit of memory with version 2 of `kubernetes/namespace`. The modules `terraform`, `terraform-aws` and `terraform-gcp` of a2p make a
`namespace` of the provider `kubernetes`, an `object-storage` and an `access` of `aws` and of `gcp`, and nothing else: another kind or another provider needs code in
[`internal/runplane/terraform/`](../../internal/runplane/terraform/) first.

## Write the version

1. Copy the latest one, then edit the copy:

   ```bash
   module=terraform/modules/kubernetes/namespace
   cp -r $module/1 $module/2
   sed -i 's/memory = "128Mi"/memory = "256Mi"/' $module/2/main.tf
   ```

2. For a resource that you add:

   - Give it the annotations of `local.annotations`, and add it to `named` in `find/main.tf`. The program then knows whose it is when the
     state is lost, and that it is gone after a release.
   - Name it in `data` of `root.json` if it holds something that cannot be made again.
   - Allow it in [`platform/gitlab-runner/access.yaml`](../../platform/gitlab-runner/access.yaml): `terraform-apply` writes it, `terraform-plan`
     reads it.

   Keep the Namespace, with its label and its annotations, the four figures of the ResourceQuota `capacity`, and the LimitRange `defaults`: a2p looks at them,
   and calls a Capacity `drifted` when one is not there.

   Put no secret in the module. The state would have it, and a plan can read every state.

3. For another version of the provider, change it in `main.tf` and `find/main.tf`, then write the lock file. `TF_DATA_DIR` keeps the downloads out of the
   module, whose directory goes into the image as it is:

   ```bash
   export TF_DATA_DIR="$(mktemp -d)"
   terraform -chdir=$module/2 init -backend=false -upgrade
   terraform -chdir=$module/2 providers lock -platform=linux_amd64 -platform=linux_arm64 -platform=darwin_arm64 -platform=darwin_amd64
   ```

## Check it

1. Validate it:

   ```bash
   export TF_DATA_DIR="$(mktemp -d)"
   terraform -chdir=$module/2 init -backend=false -lockfile=readonly
   terraform -chdir=$module/2 validate
   ```

2. Ask for its sum:

   ```bash
   go test ./cmd/a2p-terraform -run TestVersionsNeverChange
   ```

   ```text
   main_test.go:886: kubernetes/namespace/2 has changed, or is new: its sum is 2f8fc0adfbe71d1a0b485a7a93e392c0b572ffca866e71ae742eb76fbbd49cfa
   ```

   Add it to `used` in [`main_test.go`](../../cmd/a2p-terraform/main_test.go). From then on the test refuses a change of this version. While it is on no
   `main`, change the version and its sum together.

3. Run the gates:

   ```bash
   mise run check
   ```

## Send it

Merge it on GitHub, then:

```bash
git fetch origin
scripts/gitlab.sh push
```

`push` builds an image with every version, loads it into the node, and gives its name to the pipeline before `main` moves. No Capacity changes: each
file names its version.

## Offer it

1. In `~/.config/a2p/serve/config.json`, name the version in the offering of `namespace`:

   ```json
   "offerings": [
     {"kind": "namespace", "module": "terraform", "placements": ["local"], "settings": {"root_module": 2}}
   ]
   ```

   It takes the place of the namespace that a2p offers itself, so keep `local` in the list. Policies need no change for `local`.

2. Give every server the same file, and restart one after the other.
3. [Request a namespace](request-capacity.md), and read the plan on its merge request before you merge it. The tests run version 1 only, so this is the first
   run of the new one:

   ```bash
   BRANCH=refs/merge-requests/N/head scripts/gitlab.sh pipeline
   ```

A version that the image lacks shows here: `the image has no version 2 of the root module for a namespace`.

A namespace that exists keeps its version, also when its agent changes it later. [Roll the new one out](roll-out-a-version.md#a-root-module) to give it to those that exist.
