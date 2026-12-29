---
title: Make Capacities in AWS with Crossplane
description: Add a placement in an account of AWS whose buckets and roles Crossplane makes, offer it, put back a release that has no proof, upgrade the providers, and take the placement away.
audience: maintainers
---

# Make Capacities in AWS with Crossplane

**Unproven.** No account of AWS has seen what is on this page. On the local cluster, `scripts/e2e.sh crossplane-aws-offline` shows what the cluster does while AWS does not answer.

The module `crossplane-aws` makes the same buckets and roles as [`terraform-aws`](prepare-an-aws-account.md), and an agent cannot tell them apart. Choose it when changes made by hand must be set back within minutes, without a person;
otherwise take Terraform, which shows a plan before the merge ([the comparison](../explanation/run-plane/clouds.md#terraform-or-crossplane)).

## Before you begin

- [Prepare the account](prepare-an-aws-account.md), with `crossplane = true` in its file. `cluster_issuer` is that of the cluster where Crossplane runs, and AWS must be able to read it.
- **Use a cluster that has nothing else that matters.** Crossplane gives each provider every right on all Secrets and ConfigMaps of its cluster, and has no setting for it: whoever takes over such a pod has the roles of all its placements.
  The local cluster has everything in one, and is for trying only.
- The providers need three pods with 400 MiB each, up to 1 GiB while they start, and 400 MiB more for the API server. Their packages have 850 MB.

## Add the placement

1. In a checkout, on a branch, name the placement, the account, and the issuer of the ServiceAccounts whose pods will use the buckets:

   ```bash
   scripts/placement.sh crossplane-aws aws-dev-eu 111122223333 https://oidc.example.com/id/a2p
   ```

   This writes the issuer into the chart of an access, where no request can change it. Commit that.

2. Run the same command again. It writes the placement, which has the charts of the last commit. Read the files with `git status` and `git diff`, commit them, and check them:

   ```bash
   scripts/platform_test.sh && scripts/placement_test.sh
   ```

3. [Merge and send them](run-platform.md#change-what-runs). The packages are loaded with the push. Go on when these three are `Synced` and `Healthy`:

   ```bash
   kubectl --context kind-a2p -n argocd get applications aws-provider placement-aws-dev-eu a2p-placement-aws-dev-eu
   ```

A name means one place for ever: the script refuses one that exists.

## Offer it

In the [configuration](../reference/cli.md#offerings) of every server. The three members of `crossplane-aws` are those of the line that the script added to `platform/a2p/applications.yaml`, here with the commit `3f9a…`.

```json
"placements": [
  {"name": "aws-dev-eu", "provider": "aws", "account": "111122223333", "region": "eu-west-1", "residency": "eu", "environment": "development",
   "crossplane-aws": {"project": "a2p-aws-dev-eu", "repository": "http://gitlab.gitlab.svc/root/a2p.git", "revision": "3f9a0c1d2e4b5a69788796a5b4c3d2e1f0a9b8c7"}}
],
"offerings": [
  {"kind": "object-storage", "plan": "standard", "module": "crossplane-aws", "placements": ["aws-dev-eu"],
   "description": "Private, encrypted, former versions stay for 30 days", "settings": {"expire_noncurrent_days": 30}},
  {"kind": "access", "module": "crossplane-aws", "placements": ["aws-dev-eu"]}
]
```

Then [open both kinds to an agent](offer-a-plan.md#open-it-to-an-agent).

A later chart reaches the Capacities that exist [when you give it to them](roll-out-a-version.md#a-chart), and so do other settings.

An offering has one module. When you change that of a storage from `terraform-aws`, new ones are made by Crossplane, and those that exist stay with Terraform until they are released. Keep the offering of `access` by `terraform-aws` until then, beside
the new one: an access is made by the module of its storage.

## When something is wrong

`dist/a2p capacity show` has the message of Crossplane, as the agent reads it. One of a storage that names the account or the placement is replaced by `the owner has its message`: it is in the log of the server, in the line `crossplane`. What Crossplane knows, for a
storage called `stems`:

```bash
kubectl --context kind-a2p -n a2p-place-aws-dev-eu describe buckets.s3.aws.m.upbound.io a2p-os-stems
```

| It says | Do |
|---|---|
| `degraded`, with an error of `AssumeRoleWithWebIdentity` | AWS does not trust the cluster: compare the issuer, the audience and the ServiceAccount with the role `a2p-crossplane`. Crossplane tries again by itself |
| `degraded`, with `AccessDenied` | The role lacks a right |
| `degraded`, and `paused by the platform` | Remove the annotation `crossplane.io/paused` from the object |
| `failed` with `partially_applied` | Argo CD made nothing in AWS. When its job `a2p-begin-…` refused the file, that job says why, in the namespace `a2p-jobs-aws-dev-eu`: the storage or the namespace of an access is not that of its agent, or the account of the placement is another one |
| `ready`, and `It was made again` | Somebody deleted the bucket, and Crossplane made an empty one. What it held is lost |
| `failed` with `release_failed`, and `BucketNotEmpty` | Wait until the former versions have expired, or [empty the bucket](empty-a-bucket.md). The release then ends by itself. Until then the bucket keeps its settings |
| `failed` with `release_failed`, and two accounts or `the owner has its message` | The placement has the role of another account than the file: correct `account` in `platform/apps/placement-aws-dev-eu.yaml` |
| `failed` with `release_failed`, and `never had it whole` | [Put it back](#a-release-without-a-proof) |
| `drifted`, of an access whose namespace `is gone or belongs to another agent` | Have its agent release the access at once, or [release it yourself](read-the-history.md#release-the-capacity-of-an-agent-that-is-gone): the pods of the other agent could use the bucket |

Nothing in a2p tells you of these:

- **A change by hand that Crossplane set back between two looks of a2p.** It is in no phase and no event, only in the audit log of the account.
- **A second policy that somebody gave to a role by hand.** Crossplane leaves it there. Terraform would find it and take it away.
- **A file with the `uid` of another Capacity.** Crossplane takes over the bucket or the role that has the name, and does not compare its owner. Look at the `uid` in a merge request that a2p did not make.

## A release without a proof

That nothing is in the cluster does not say that AWS removed it: a cluster that was built again has nothing either. So a2p says `released` only when this cluster wrote down that it had the Capacity and removed it.

1. Put the file of the Capacity back on `main`, with a commit that reverts the merge of its release.
2. Wait until the cluster has it. Crossplane finds the bucket or the role by its name, and takes it over:

   ```bash
   kubectl --context kind-a2p -n a2p-jobs-aws-dev-eu get configmap a2p-UID -o jsonpath='{.data.state}'     # made
   ```

3. Remove the file again, with a second commit. The phase becomes `released` when AWS has deleted it.

A file that the cluster refused from the beginning cannot be put back. Look into the account for the name. When nothing is there, write it down yourself:

```bash
kubectl --context kind-a2p -n a2p-jobs-aws-dev-eu create configmap a2p-UID \
  --from-literal=kind=access --from-literal=name=encoder --from-literal=owner=AGENT-ID --from-literal=state=ended
```

## Upgrade the providers

The new version replaces the former one at once, for every placement of the cluster, and minor versions rename fields. Do it first in the cluster of a placement whose loss does not matter.

1. Read [the release notes](https://github.com/crossplane-contrib/provider-upjet-aws/releases) for the kinds that the charts use, which [`activation.yaml`](../../platform/aws-provider/activation.yaml) lists.
2. Change the version of the three packages in [`platform/aws-provider/provider.yaml`](../../platform/aws-provider/provider.yaml) together, and check it:

   ```bash
   scripts/platform_test.sh && scripts/placement_test.sh
   ```

3. [Merge and send it](run-platform.md#change-what-runs). The packages are loaded with the push. The three of AWS must say `True` twice, with the new version:

   ```bash
   kubectl --context kind-a2p get providers.pkg.crossplane.io
   ```

4. See that what exists still works: each is `ready`, observed after the upgrade.

   ```bash
   dist/a2p capacity list
   ```

A field that the charts use has another name: change the charts, and [roll the new commit out](roll-out-a-version.md#a-chart). To go back, revert the commit and send it.

## After the loss of the cluster

[Start the platform with the saved `main`](recover.md#the-whole-cluster). Every bucket and role is found by its name and taken over with what it holds: nothing is made twice.

- A new cluster signs with other keys. Publish the documents of its issuer again, else AWS refuses the providers, and every Capacity is `degraded` meanwhile.
- A release that was merged and not carried out is `failed`: [put it back](#a-release-without-a-proof).

After a loss of GitLab, [compare first](run-platform.md#a-gitlab-that-was-restored-to-an-earlier-time): Argo CD deletes in AWS what `main` does not have.

## Take it away

1. [Release everything in it](offer-a-plan.md#take-it-away), and remove it from the configuration of every server.
2. In one commit, remove `platform/apps/a2p-placement-aws-dev-eu.yaml`, `platform/apps/placement-aws-dev-eu.yaml`, `platform/access-aws/files/issuers/aws-dev-eu`, `capacity/crossplane-aws/aws-dev-eu/` and its line in
   `platform/a2p/applications.yaml`. Send it, and wait until both Applications are gone.
3. If it was the last one, remove `platform/apps/aws-provider.yaml` with a second commit. The providers go, with their kinds.
4. No commit removes the two namespaces, because they say what AWS has or had. Once you need the records of the releases no more:

   ```bash
   kubectl --context kind-a2p delete namespace a2p-place-aws-dev-eu a2p-jobs-aws-dev-eu
   ```

`scripts/platform.sh down` stops while a Capacity of such a placement lives, because Crossplane would delete it in AWS too.
