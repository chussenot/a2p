---
title: Make Capacities in Google Cloud with Crossplane
description: Add a placement in a project of Google Cloud whose buckets and grants Crossplane makes, offer it, read what is wrong, and take the placement away.
audience: maintainers
---

# Make Capacities in Google Cloud with Crossplane

**Unproven.** No project of Google Cloud has seen what is on this page, and no cluster has run it yet: on the local one, `scripts/e2e.sh crossplane-gcp-offline` tries what the cluster does while Google does not answer. The charts were compared with the root modules of Terraform, and Terraform's provider for Google, on which Crossplane's is built, ran against a stand-in.

The module `crossplane-gcp` makes the same buckets and grants as [`terraform-gcp`](prepare-a-gcp-project.md), and an agent cannot tell them apart. When to choose it is as [on AWS](make-with-crossplane-on-aws.md).

## Before you begin

- [Prepare the project](prepare-a-gcp-project.md), with `crossplane = true` in its file. For GKE, `crossplane_issuer` too.
- **Use a cluster that has nothing else that matters**, for [the same reason](make-with-crossplane-on-aws.md#before-you-begin) as on AWS. Here all placements of a cluster have one identity too: the provider's ServiceAccount can become `a2p-crossplane` in each of their projects.
- The provider needs two pods, with up to 1 GiB each.

## Add the placement

1. In a checkout, on a branch, name the placement, the project, its number, and the audience of the pods that will use the buckets:

   ```bash
   number="$(gcloud projects describe example-a2p-dev --format='value(projectNumber)')"
   audience="$(terraform -chdir=terraform/bootstrap/gcp output -raw audience)"
   scripts/placement.sh crossplane-gcp gcp-dev-eu example-a2p-dev "$number" "$audience"
   ```

   This writes the pool of these pods into the chart of an access, where no request can change it. Commit that.

2. Run the same command again. It writes the placement, which has the charts of the last commit. Read the files with `git status` and `git diff`. The credentials in `platform/gcp-provider/places.yaml` have no secret, and must be those that the project gives:

   ```bash
   terraform -chdir=terraform/bootstrap/gcp output -raw crossplane | jq .
   ```

   Commit the files, and check them:

   ```bash
   scripts/platform_test.sh && scripts/placement_test.sh
   ```

3. [Merge and send them](run-platform.md#change-what-runs). The packages are loaded with the push. Go on when these three are `Synced` and `Healthy`:

   ```bash
   kubectl --context kind-a2p -n argocd get applications gcp-provider placement-gcp-dev-eu a2p-placement-gcp-dev-eu
   ```

A name means one place for ever: the script refuses one that exists.

## Offer it

In the [configuration](../reference/cli.md#offerings) of every server. The first three members of `crossplane-gcp` are those of the line that the script added to `platform/a2p/applications.yaml`, here with the commit `3f9a…`. The other two are what you gave to the script.

```json
"placements": [
  {"name": "gcp-dev-eu", "provider": "gcp", "account": "example-a2p-dev", "region": "europe-west1", "residency": "eu", "environment": "development",
   "crossplane-gcp": {"project": "a2p-gcp-dev-eu", "repository": "http://gitlab.gitlab.svc/root/a2p.git", "revision": "3f9a0c1d2e4b5a69788796a5b4c3d2e1f0a9b8c7",
     "audience": "//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster", "number": "210987654321"}}
],
"offerings": [
  {"kind": "object-storage", "plan": "gcs-standard", "module": "crossplane-gcp", "placements": ["gcp-dev-eu"],
   "description": "Private, encrypted, former versions stay for 30 days", "settings": {"expire_noncurrent_days": 30, "soft_delete_days": 30}},
  {"kind": "access", "module": "crossplane-gcp", "placements": ["gcp-dev-eu"]}
]
```

Then [open both kinds to an agent](offer-a-plan.md#open-it-to-an-agent). Later charts, other settings and a change from `terraform-gcp` are as [on AWS](make-with-crossplane-on-aws.md#offer-it).

## When something is wrong

`dist/a2p capacity show` has the message of Crossplane. An agent does not read one that names the project, its number or the placement: that is in the log of the server. What Crossplane knows, for a storage called `stems` and an access called `encoder` that reads it:

```bash
kubectl --context kind-a2p -n a2p-place-gcp-dev-eu describe buckets.storage.gcp.m.upbound.io a2p-os-stems
kubectl --context kind-a2p -n a2p-place-gcp-dev-eu describe bucketiammembers.storage.gcp.m.upbound.io a2p-acc-encoder-read-only
```

| It says | Do |
|---|---|
| `degraded`, and an error about a token or credentials | Google does not trust the provider: compare the issuer of the cluster, and `platform/gcp-provider/places.yaml`, with the output `crossplane` of the bootstrap |
| `degraded`, with an error 403 | The account lacks a right, or [somebody else has a bucket of this name](#a-bucket-of-somebody-else) and it cannot be read. The row below is about one that can |
| `degraded`, and in the log that the bucket is `in the project` of another number | Somebody made a bucket of this name before. Names are those of the whole world. Nobody gets an access to it. [Release the Capacity, and end the release yourself](#a-bucket-of-somebody-else) |
| `degraded`, and `with the labels of something else` | A file has the name and the id of a bucket that another file made. You see this for a moment only: Crossplane writes the labels of the file on the bucket, and then counts it as that of the file. Find the commit that added the file. Do not simply remove it: Crossplane would delete the bucket if it is empty |
| `provisioning`, of an access, for more than some minutes | Google has not said whose the bucket is, and nobody gets an access before. Look at the storage: while it is `degraded`, its reason is that of the access too |
| `degraded`, of an access that was `ready`, and in the log that the bucket is `in the project` of another number | The bucket went, and somebody else made one of its name. The grant is on theirs now. Have the agent stop its pods, and release the access and the storage |
| `drifted` after a change of the role | The grant of the former role is still there: read what its object says, `a2p-acc-encoder-read-write` |
| `unknown` for every storage | The provider does not run. It translates between the versions of a `Bucket`, so the cluster cannot read one without it |
| `ready`, and `It was made again` | Somebody deleted the bucket, and Crossplane made an empty one. What it held [can be brought back](recover.md#a-bucket-that-was-deleted-in-google-cloud) for some days |
| `failed` with `release_failed`, and in the log `could not delete non-empty bucket` | Crossplane may not list the objects, so the message has an error 403 too. Wait until the former versions have expired, or [empty it](empty-a-bucket.md). The release then ends by itself |
| `failed` with `release_failed`, and `never had it whole` | [Put it back](make-with-crossplane-on-aws.md#a-release-without-a-proof), as on AWS |

Nothing in a2p tells you of these:

- **A change by hand that Crossplane set back between two looks of a2p**, as [on AWS](make-with-crossplane-on-aws.md#when-something-is-wrong).
- **A file with the name and the id of a bucket that Terraform made, or that another file had.** Crossplane takes the bucket over and writes its own labels on it, so the message above is gone before most people look. Look at the `uid` in a merge request that a2p did not make.
- **Another grant on a bucket**, which somebody gave by hand or with a stolen identity. Crossplane looks only at its own. [See who has rights on the buckets](prepare-a-gcp-project.md#see-who-has-rights-on-the-buckets).

### A bucket of somebody else

Release the Capacity, and request another one: its bucket gets another name. The release does not end by itself. Google does not let Crossplane delete the bucket, and the finalizer keeps the object, so the phase stays `failed` with `release_failed`.

Look once more whose the bucket is. This must print nothing, because a bucket of your own would stay at Google for ever:

```bash
gcloud storage buckets list --project=example-a2p-dev --format='value(name)' | grep -x a2p-os-stems-3f9a1c20b7e4
```

Then let the object go. The release ends, and nothing happens to the bucket. What a2p says about the days that Google keeps it is not true of this one.

```bash
kubectl --context kind-a2p -n a2p-place-gcp-dev-eu patch buckets.storage.gcp.m.upbound.io a2p-os-stems \
  --type merge --patch '{"metadata":{"finalizers":null}}'
```

## Upgrade the provider

Change the version of both packages in [`platform/gcp-provider/provider.yaml`](../../platform/gcp-provider/provider.yaml) together, as [on AWS](make-with-crossplane-on-aws.md#upgrade-the-providers). Read
[the release notes](https://github.com/crossplane-contrib/provider-upjet-gcp/releases).

## After the loss of the cluster

Everything is as [on AWS](make-with-crossplane-on-aws.md#after-the-loss-of-the-cluster), except for an access whose role was being changed. Only the lost cluster knew of the grant of the former role. The new one makes that of the new role, and the access is `ready` while
its pods still have the former rights too.

So once every Capacity is `ready` again, [compare the rights on each bucket with `main`](prepare-a-gcp-project.md#see-who-has-rights-on-the-buckets), and take off what is too much.

## Take it away

1. [Release everything in it](offer-a-plan.md#take-it-away), and remove it from the configuration of every server.
2. In one commit, remove `platform/apps/a2p-placement-gcp-dev-eu.yaml`, `platform/apps/placement-gcp-dev-eu.yaml`, `platform/access-gcp/files/pools/gcp-dev-eu`, `capacity/crossplane-gcp/gcp-dev-eu/`, its key in
   `platform/gcp-provider/places.yaml` and its line in `platform/a2p/applications.yaml`. Send it, and wait until both Applications are gone.
3. If it was the last one, remove `platform/apps/gcp-provider.yaml` with a second commit. The provider goes, with its kinds.
4. No commit removes the two namespaces, because they say what Google has or had. Once you need the records of the releases no more:

   ```bash
   kubectl --context kind-a2p delete namespace a2p-place-gcp-dev-eu a2p-jobs-gcp-dev-eu
   ```

`scripts/platform.sh down` stops while a Capacity of such a placement lives, because Crossplane would delete it in Google Cloud too.
