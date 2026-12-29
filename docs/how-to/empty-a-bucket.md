---
title: Empty a bucket whose release waits
description: End the release of an object storage whose bucket still has objects or former versions, by waiting or by emptying it as an administrator of the account.
audience: maintainers
---

# Empty a bucket whose release waits

**Unproven.** No account of AWS has seen what is on this page. The commands were tried against a stand-in for AWS.

AWS removes no bucket that has an object, a former version or a delete marker. The release of an `object-storage` is then `failed` with the reason `release_failed`, and its message says `BucketNotEmpty`.
No alert says so. The bucket keeps its settings and stays closed.

No role of a2p can delete an object: this is for an administrator of the account.

## See what is left

```bash
dist/a2p capacity show object-storage.stems      # its uid, its placement, its agent
bucket=a2p-os-stems-3f9a1c20b7e4                 # a2p-os-NAME- and the 12 digits that follow cap- in the uid
export AWS_DEFAULT_REGION=eu-west-1              # that of the placement
aws s3api list-objects-v2 --bucket "$bucket" --max-items 20
```

| It lists | Then |
|---|---|
| No object | Only former versions and delete markers are left. They expire after the days of the plan, and the release ends by itself: wait, unless somebody needs the name now |
| Objects | They never expire. Ask the agent's owner whether they are wanted: the release was merged, but nothing was destroyed yet |

If they are, the agent requests another `object-storage`, with another name, and you copy them there.

## Empty it

**This destroys every object and every former version, and nothing can bring them back.** Check the name of the bucket once more:

```bash
aws s3api get-bucket-tagging --bucket "$bucket"      # a2p:capacity and a2p:uid are those of the release
```

```bash
while aws s3api list-object-versions --bucket "$bucket" --no-paginate --output json |
  jq --exit-status '{Objects: [(.Versions // [])[], (.DeleteMarkers // [])[] | {Key, VersionId}], Quiet: true} | select(.Objects != [])' >page.json; do
  aws s3api delete-objects --bucket "$bucket" --delete file://page.json --output json >answer.json || break
  jq --exit-status '.Errors // empty' answer.json && break      # what AWS refused to delete
done
```

It deletes up to 1000 versions at a time, and prints nothing when all went well. This must then list no `Versions` and no `DeleteMarkers`:

```bash
aws s3api list-object-versions --bucket "$bucket" --max-items 1
```

## End the release

| Module, in `a2p capacity show` | What ends it |
|---|---|
| `crossplane-aws` | Crossplane, which goes on trying |
| `terraform-aws` | The next daily job `finish` of the placement, or [run it now](repair-a-terraform-capacity.md#a-release-did-not-end) |

The phase is then `released`, and the name is free.
