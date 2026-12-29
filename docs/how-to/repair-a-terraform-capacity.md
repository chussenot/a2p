---
title: Repair a Capacity that Terraform makes
description: Find what Terraform said of a requested namespace, or of a bucket or an access in a cloud, then go on after a killed job, a lock that was left, a release that did not end, or a resource that somebody deleted.
audience: maintainers
---

# Repair a Capacity that Terraform makes

For a namespace that an [offering](../reference/cli.md#offerings) made: `format 2` below. For `format 1`, only the
[job of its directory](#a-namespace-of-format-1) can be run again. What differs in a cloud is under [A bucket or an access in a cloud](#a-bucket-or-an-access-in-a-cloud).

First define:

```bash
export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
dist/a2p capacity show namespace.team-a      # its uid, its module, its placement, its executions
uid=cap-…                                    # the one it says
project=projects/root%2Fa2p
```

## See what Terraform said

The condition `Applied` of the Capacity has the first error and the number of the pipeline. The log of the job `apply local` has the details and the plan,
from the line `== apply namespace.team-a` on: open the pipeline in [GitLab](run-platform.md#use-gitlab), or print its last lines:

```bash
BRANCH=main scripts/gitlab.sh pipeline
```

The messages of the program, and their meaning, are in the [reference](../reference/a2p-terraform.md#what-it-refuses).

## Apply again

Once the cause is gone, start a pipeline for `main`. It brings every Capacity to what `main` says:

```bash
scripts/gitlab.sh api "$project/pipeline" --data ref=main
```

It does not go on with a release. [This does](#a-release-did-not-end).

An older job that you run again does no harm: it reads the newest `main`.

## A job was killed

The condition says `The job of pipeline N is failed, and nobody can tell from it what became of this.` Some resources may exist, and the state may still be locked.

[Apply again](#apply-again). For a release, retry the job in GitLab, or [run the schedule](#a-release-did-not-end). What the killed job made is taken over and not made twice.
A lock older than an hour is given back by the program itself. A younger one makes it wait for 10 minutes, then fail with `Error acquiring the state lock`:
try later, or [remove the lock](#a-lock-was-left).

## A lock was left

This is for a lock that you do not want to wait for, and for `terraform force-unlock failed` in the log.

1. See in GitLab that no job of the placement runs.
2. Remove the lock, then [apply again](#apply-again):

   ```bash
   kubectl --context kind-a2p -n terraform delete lease "lock-tfstate-default-$uid-state"
   ```

## A release did not end

The Capacity stays `failed` or `releasing`, and its name is not free. Each day at 03:17 UTC the job `finish local` tries again every release that has not ended,
so when the cause goes away by itself there is nothing to do.

To try now:

```bash
schedule="$(scripts/gitlab.sh api "$project/pipeline_schedules" | jq '.[] | select(.description == "refresh and finish").id')"
scripts/gitlab.sh api "$project/pipeline_schedules/$schedule/play" --request POST
```

The job succeeds even when a release has not ended. Its log then lists it after `Not ended yet:`:

| Message | Do |
|---|---|
| `… is in use by <path>: nothing is removed` | Have the agent release what that file is for, or remove the file from `main` |
| `the image has no version N of the root module for a namespace` | Put the version back in `terraform/modules/`, and [send it](write-a-root-module.md#send-it) |
| `google_storage_bucket_iam_member.this would be made or removed before the release` | The state of an access in Google Cloud was lost while its role was being changed, so both grants are there. Put its file back on `main` as it was, with a commit that reverts the merge of its release: the job `apply` takes the former grant away. Then remove the file again. Tried with Terraform's provider and a stand-in for Google |
| `… still exists` | Something holds it: `kubectl describe` says what |
| Another one | It is of Terraform or of Kubernetes: read the details above it in the log |

Do not delete the state to get rid of a release: `released` needs a job that found nothing left.

## Somebody deleted or changed a resource

| What | Do |
|---|---|
| The quota or the limit range, deleted or changed | [Apply again](#apply-again): it is made again as `main` says |
| The namespace, deleted | Have the agent release the Capacity and request it again. The program does not make an empty one in its place: `… held data and was deleted` |
| The state | Nothing. The next job finds the resources by their annotations and takes them over |
| Somebody made a namespace with that name first: `… exists and is not of this Capacity: nothing is changed` | Remove theirs if nobody needs it, and [apply again](#apply-again). Otherwise have the agent release the Capacity and take another name |
| Somebody deleted the bucket, and somebody else then made one of its name, in a project of their own: `… was deleted, and somebody else has one of its name` | Have the agent stop the pods that use it, release the storage, and request another one. Terraform changes nothing of that bucket, and the release leaves it as it is |

## A bucket or an access in a cloud

**Unproven**: no account of AWS and no project of Google Cloud has seen it. The jobs have the name of the placement: `apply aws-dev-eu`, `finish aws-dev-eu`.

| You see | Do |
|---|---|
| `release_failed`, and `BucketNotEmpty`, or in Google Cloud `could not delete non-empty bucket` | Wait until the former versions have expired, or [empty the bucket](empty-a-bucket.md). The job `finish` then ends the release |
| `drifted`, because somebody deleted the bucket. A job says `aws_s3_bucket.this held data and was deleted`, or `google_storage_bucket.this` | What it held is lost in AWS. Google Cloud [keeps it for some days](recover.md#a-bucket-that-was-deleted-in-google-cloud). Have the agent release the storage and request another one |
| `drifted`, because somebody changed a setting of the bucket, a policy of the role or the grant | [Apply again](#apply-again) |
| `drifted`, of an access whose namespace `is gone or belongs to another agent` | Have its agent release the access at once, or [release it yourself](read-the-history.md#release-the-capacity-of-an-agent-that-is-gone): the pods of the other agent could use the bucket |
| `unknown` with `evidence_stale` | The daily job [did not run](answer-an-alert.md#a2pevidencegetsold) |
| A lock that you do not want to wait for | See that no job of the placement runs. Then delete the object `capacity/UID.tfstate.tflock` of the bucket `a2p-state-…`, in Google Cloud `capacity/UID/default.tflock`, as an administrator there |

`capacity show` says `the owner has its message` instead of one that names the account or the placement, as the agent reads it. The log of the server has it in the line `terraform`.

## A namespace of format 1

It was requested before there was an offering, and shares one state with [`terraform/platform/`](provide-resources-with-terraform.md). The condition `Applied`
only names the pipeline. Its job is `apply terraform/platform`, which applies the whole directory, releases too: run it again in GitLab, or
[start a pipeline](#apply-again).
