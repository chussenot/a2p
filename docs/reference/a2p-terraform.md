---
title: Terraform for each Capacity
description: The program a2p-terraform, its jobs, the files it reads, the document it writes, and what a root module must have.
audience: contributors, maintainers
---

# Terraform for each Capacity

`a2p-terraform` runs Terraform in GitLab's jobs for the Capacities of the modules `terraform`, `terraform-aws` and `terraform-gcp` that an
[offering](cli.md#offerings) made: each has a file, a state and a lock of its own
([why](../explanation/decisions/0020-terraform-per-capacity.md)). `a2p serve` never starts it.

## Commands

| Command | Does |
|---|---|
| `plan --commit C` | Prints what merging the commit C would change on the newest `main`, which can be more than what its branch changed. Changes nothing, and writes no [document](#document) |
| `apply --before B --commit C` | Brings the Capacities whose files changed between B and C to what the newest `main` says of them. A file that is gone is a release. Without B, or with a B of zeros: every file on `main`, and no release |
| `finish` | Goes on with every release that has not ended, in another order each time |
| `refresh` | Compares what exists with every file on `main`, and changes nothing |

| Flag | Value | Default |
|---|---|---|
| `--placement` | The [placement](cli.md#placements) of the job | None: required |
| `--place` | [Where it is](#place), in JSON | None: required |
| `--repository` | The clone of the project of requests, with its whole history | `.` |
| `--modules`, `--providers` | The directories of the [root modules](#root-module) and of Terraform's providers | `/modules`, `/providers` |
| `--evidence` | The directory for the documents. It is emptied first | `evidence` |
| `--job-limit` | How long a job can live. An older lock is of a job that was killed: it is given back. The program ends after nine tenths of it, with its documents, because GitLab keeps nothing of a job that it stops | `1h` |
| `--lock-timeout` | How long to wait for the lock of a job that may live. Then `Error acquiring the state lock` | `10m` |
| `--shard` | `N/M`: which part of the Capacities `finish` and `refresh` handle | `1/1` |

| Exit code | When |
|---|---|
| 0 | Every Capacity was handled. For `finish`, also when a release has not ended: the log lists them after `Not ended yet:` |
| 1 | A Capacity failed, the others were handled all the same; or the job could not begin, or was stopped |
| 2 | Usage error |

The log has, for each Capacity, `== <command> <id>, <uid> at <commit>`, Terraform's plan, the errors of Terraform with
their details, and `FAILED: <uid>: <message>`. Then it counts: `apply: 2 of 3`. Its first line has the audience
and the subject of the job's GitLab id token, never the token.

The project of requests needs these settings. `scripts/gitlab.sh` makes them on the local platform:

| Setting | Why |
|---|---|
| Merge method: merge commit or squash | The program follows the first parents of `main`. With fast-forward merges every commit of a branch would count |
| Pipelines must succeed, and a skipped one does not count | The plan is what says that a merge removes more than GitLab shows. Include the template first: a request without a pipeline cannot be merged |
| Template of the merge commit's message without the title of the request | `[skip ci]` there would keep the merge from being applied. In the title before the plan has begun, it makes GitLab skip the plan, and then refuse the merge |

Before it changes something, the program reads `main` again, also after it waited for a lock. When `main` or the state changed meanwhile, it starts that
Capacity again: 5 tries at most.

### What it refuses

| Message | Meaning |
|---|---|
| `main has no file of <uid>, and no commit that removed one: nothing is done` | Only a commit of `main` that removes the file releases. What happened inside a merged branch does not count |
| `<path> has no uid` | It is missing, or is not one |
| `<path> was removed, and never had a uid` | Nothing says which Capacity it was of. One that became unreadable before it was removed is released with what it said last |
| `the branch has merges, and GitLab does not show all that merging it does: rebase it on main` | Such a branch can say that it knows a file of `main` and lack it: its merge removes the file, though no commit and no diff does |
| `it cannot be merged` | It is in conflict with `main` |
| `<path> was moved from <path>: a Capacity keeps its file` | The path of a `uid` is the first one that `main` had it at |
| `<path> was the file of another Capacity: remove that one first` | A commit replaced the `uid`. The former Capacity would end without a release. A commit that puts the former `uid` back corrects it |
| `<path> and <path> are both for <uid or id>` | Two files have one `uid`, or one kind and name, whatever the engine |
| `<path> is not a file that a2p writes, and its engine could apply it` | A merge request has a file below `capacity/`, for whatever engine, whose path or content a2p would not have written. `README.md` may be there |
| `<id> is in use by <path>: nothing is removed` | Another file names the Capacity that would be released |
| `<id> names as its <parameter> <id>, which is not the one of its owner in this placement: nothing is granted` | What the file names belongs to another agent, or is a later Capacity of the same name. `refresh` does not look at this |
| `<id> names a <parameter> that is not on main: nothing is granted` | The same, when nothing of that name is there |
| `<id> has ended, and does not come back: it needs a new request` | The file of a released Capacity is there again |
| `<address> exists and is not of this Capacity: nothing is changed` | A resource with that name has another owner or `uid`, or none |
| `<address> holds data, and this would remove it: that needs a release and a new request` | A change would replace or delete one of the `data` of the root module |
| `<address> held data and was deleted: it is not made again, that needs a release and a new request` | By hand, or by a release that was reverted after it began. An empty one would hide the loss |
| `<address> was deleted, and somebody else has one of its name: it needs a release and a new request` | Terraform finds one by the name, and it is not in the account of the placement. A release takes it out of the state and leaves it as it is |
| `the image has no version <N> of the root module for a <kind>` | Also for a release |
| `the file means the account … and the region …, and the placement … is … and … here` | The configuration of a2p and that of the pipelines disagree |
| `the identity of the job is in the account …, and the placement … in …` | The runner has the identity of another account |
| `the state of this uid belongs to another Capacity` | The kind, the name or the owner is not the one the state was made for |

## Files it reads

`capacity/<module>/<placement>/<kind>/<name>.json`, which a2p's merge requests write. The module is `terraform` for a
placement in a cluster, and `terraform-<provider>` for one in a cloud. An unknown member is an error.

```json
{
  "format": 2,
  "kind": "namespace",
  "name": "team-a",
  "uid": "cap-5f0c1d2e3a4b5c6d7e8f901234567890",
  "owner": "agt-0123456789abcdef0123456789abcdef",
  "parameters": {
    "cpu_millicores": 500,
    "memory_mib": 512,
    "pods": 5
  },
  "settings": {
    "root_module": 1
  }
}
```

| Member | Value |
|---|---|
| `format` | `2`. Format 1 is `terraform/platform/capacity/<name>.json`, which this program does not handle: the job [`apply terraform/platform`](harness.md#gitlab-pipeline) does |
| `kind`, `name` | As in the path |
| `uid` | Of the Capacity, for ever: `cap-` and 32 hexadecimal digits. Its state is found by it |
| `owner` | The id of the agent |
| `target` | `account` and `region`, for a cloud. Absent for a cluster |
| `parameters` | What the agent asked for |
| `service_uid` | The `uid` of the Capacity that the parameter `service` names. Absent for a kind without that parameter |
| `settings` | `root_module`: the [version](#root-module), from the offering |

From the repository of requests the program reads only the JSON files of the directories of requests, as data. It runs nothing from there.

## Document

`apply`, `finish` and `refresh` write `evidence/<uid>.json` for each Capacity. It is in the artifact of the job, and a2p
reads it there. An unknown member is an error, and so are more than 64 KiB.

```json
{
  "schema": 1,
  "uid": "cap-5f0c1d2e3a4b5c6d7e8f901234567890",
  "capacity": "namespace.team-a",
  "module": "terraform",
  "placement": "local",
  "revision": "51980846e79c49939a9d9dbf7e1f47c2e39502c0",
  "action": "apply",
  "outcome": "failed",
  "ended": false,
  "began_at": "2026-12-29T00:45:17.734247761Z",
  "ended_at": "2026-12-29T00:45:21.332499295Z",
  "resources": [
    {
      "type": "kubernetes_limit_range_v1",
      "name": "this",
      "state": "matching",
      "health": "working"
    },
    {
      "type": "kubernetes_namespace_v1",
      "name": "this",
      "state": "matching",
      "health": "working"
    },
    {
      "type": "kubernetes_resource_quota_v1",
      "name": "this",
      "state": "different",
      "health": "working"
    }
  ],
  "message": "Failed to update resource quota: refused by the test"
}
```

| Member | Value |
|---|---|
| `schema`, `module` | `1`, and the module whose file this is |
| `uid`, `capacity`, `placement` | Whose it is |
| `revision` | The commit of `main` that was read, which can be newer than the one that started the job |
| `action` | `apply`, `finish` or `refresh` |
| `outcome` | `succeeded` or `failed` |
| `ended` | `true` proves that the Capacity was released and that nothing of it is left. Nothing else does |
| `began_at`, `ended_at` | When the work on this Capacity began and ended |
| `resources` | Each resource of the root module, by `type` and `name`, as found at the end |
| `resources[].state` | `matching`, `different` (also when the one with that name is not of this Capacity) or `absent` |
| `resources[].health` | `working`, `pending` or `broken`; empty for an absent one |
| `message` | The first line of the error, without the ids of a request to AWS, 300 characters at most. The rest is in the log only |

It has no attribute of a resource and no secret.

a2p reads the document of the pipeline that carried out the accepted commit, of the last pipeline that a person started
since, and of the last schedule that ended. It counts only when its `revision` has the accepted commit. The resources of
a `namespace` are read from Kubernetes instead ([phases](capacity-api.md#phases)). Of what is in a cloud, a2p knows what the newest of these
documents says, the scheduled one included, and nothing else. When it is older than the placement allows, the phase is `unknown`.

## Jobs

[`templates/a2p-terraform.yml`](../../templates/a2p-terraform.yml) has four jobs for one placement: include it once for each.

| Job | Runs on | Command | Runner | Artifact |
|---|---|---|---|---|
| `plan <placement>` | Every merge request | `plan` | `plan_tags` | None |
| `apply <placement>` | A push to the default branch that changes `capacity/terraform*/<placement>/`. A pipeline that a person starts for that branch: every file | `apply` | `apply_tags` | `evidence/`, kept for ever |
| `finish <placement>` | A schedule of the default branch | `finish` | `apply_tags` | `evidence/`, 30 days |
| `refresh <placement>` | A schedule of the default branch | `refresh` | `plan_tags` | `evidence/`, 30 days |

| Input | Meaning | Default |
|---|---|---|
| `placement` | Its name, as in a2p's configuration | None: required |
| `place` | [Where it is](#place), in JSON | None: required |
| `image` | The image with the program, the root modules and the providers | None: required |
| `plan_tags` | Tags of the runner whose identity reads | None: required |
| `apply_tags` | Tags of the runner whose identity writes, for protected branches only | None: required |
| `timeout` | How long a job can live. Also the `--job-limit` | `1h` |

Each job has a GitLab id token for a cloud: its audience is `a2p:<placement>:plan` for `plan` and `refresh`,
`a2p:<placement>:apply` for the two others.

The project that includes the template is not the project of requests: [how the cluster has it](harness.md#gitlab-pipeline).

### Place

| Member | Value |
|---|---|
| `provider` | The directory of the root modules: `kubernetes`, `aws` or `gcp` |
| `account`, `region` | Of the cloud. Empty for a cluster |
| `roles` | For a cloud, and needed there: `plan`, the role that `plan` and `refresh` take, and `apply`, the one for `apply` and `finish`. Both are in the account. For `gcp`, the addresses of two service accounts |
| `federation` | For `gcp`, and needed there: the provider of the workload identity pool that knows the jobs, `//iam.googleapis.com/projects/…/providers/…` |
| `workloads` | What a root module must know of the pods that use a Capacity. For `aws`: `issuer`, the address of who issues the tokens of the cluster. For `gcp`: `pool`, the workload identity pool of the clusters. Absent when no root module needs it |
| `terraform.backend` | A backend of Terraform. `{uid}` must be in it, and becomes the id of the Capacity |
| `terraform.provider` | The settings of each provider of the root modules, by its name |

An unknown member is an error. The variables `TF_*`, `AWS_*`, `GOOGLE_*`, `GCLOUD_*` and `CLOUDSDK_*` of a job do not reach Terraform.

For an account of AWS, the state is an object in a bucket that its administrator made:

```json
{
  "provider": "aws", "account": "111122223333", "region": "eu-west-1",
  "roles": {"plan": "arn:aws:iam::111122223333:role/a2p-plan", "apply": "arn:aws:iam::111122223333:role/a2p-apply"},
  "workloads": {"issuer": "https://oidc.example.com/id/a2p"},
  "terraform": {
    "backend": {"s3": {"bucket": "a2p-state", "key": "capacity/{uid}.tfstate", "region": "eu-west-1", "use_lockfile": true}},
    "provider": {"aws": {"region": "eu-west-1"}}
  }
}
```

The job exchanges its token for a session of one hour of that role, called `a2p-<pipeline>-<command>`, for Terraform's backend and provider alike. It has no key, and
does not start without a role, a token and the number of its pipeline.

[How to prepare an account](../how-to/prepare-an-aws-account.md) gives this document as an output.

For a project of Google Cloud, `backend` is `{"gcs": {"bucket": "…", "prefix": "capacity/{uid}"}}`, and `provider` is `{"google": {"project": "…", "region": "…"}}`. The job exchanges its token for a session of that service account.
A plan writes no state there, not even an empty one: it asks first whether there is one. [How to prepare a project](../how-to/prepare-a-gcp-project.md) gives this document as an output.

For the placement `local`, the state is the Secret `tfstate-default-<uid>-state` and its lock the Lease
`lock-tfstate-default-<uid>-state`, both in the namespace `terraform`.

## Root module

A directory `terraform/modules/<provider>/<kind>/<version>/`. The versions count from 1, and a file on `main` names its own in
`settings.root_module`. A version that is in use never changes. The image has all of them, of each provider that a
placement of the pipeline has.

| File | Has |
|---|---|
| `main.tf` | The resources, the variable `capacity` and the output `health` |
| `find/main.tf` | A module with data sources only, the same variable, and the outputs `found` and `account` |
| `root.json` | What the program must know of the module |
| `.terraform.lock.hcl` | The versions and sums of the providers, for both modules |

Neither module configures a provider or a backend.

| Member of `capacity` | Value |
|---|---|
| `uid`, `owner`, `kind`, `name`, `parameters`, `settings` | As in the file |
| `resource_name` | The name that a2p gives the Capacity in the cluster: `a2p-ns-team-a` |
| `service_uid` | As in the file, empty without a service |
| `placement`, `account`, `region`, `workloads` | Of the placement |
| `releasing` | `true` only in the step before a release that `prepare` asks for |

A module declares the members that it uses.

| Output | Value |
|---|---|
| `health` | `pending` or `broken` for each resource that exists and does not work, by its address. `{}` when there is nothing to say |
| `found` | What the provider has under the names of the Capacity: for each address in `main.tf`, `id` (for an import), `uid` and `owner` (`null` when the resource does not say). What does not exist is not there |
| `account` | The account of the job's identity, `null` for a cluster. It must be that of the placement |

| Member of `root.json` | Value | Default |
|---|---|---|
| `data` | Addresses of the resources that hold data. While the file is on `main` none is deleted, replaced, or made again after somebody deleted it. One that exists, though its creation was reported as failed, is kept and completed | None |
| `loss` | What a release destroys, in a sentence for the plan of the merge request | Empty |
| `prepare` | `true`: before a release, the module is applied once more with `releasing` set, to take off a protection | `false` |
| `forget` | Addresses that a release leaves out of the state without deleting them: settings that end with their resource | None |

An unknown member is an error. The modules of today:

| Kind | Provider | Versions |
|---|---|---|
| `namespace` | `kubernetes` | [`1`](../../terraform/modules/kubernetes/namespace/1/main.tf): the Namespace, its ResourceQuota `capacity`, its LimitRange `defaults` |
| `object-storage` | `aws` | [`1`](../../terraform/modules/aws/object-storage/1/main.tf): a bucket `a2p-os-<name>-<12 digits of the uid>`: private, encrypted, with versions. Setting `expire_noncurrent_days`: after how many days a former version ends |
| `access` | `aws` | [`1`](../../terraform/modules/aws/access/1/main.tf): a role `a2p-acc-<name>-<12 digits of the uid>` that one ServiceAccount can take, with one policy for one bucket |
| `object-storage` | `gcp` | [`1`](../../terraform/modules/gcp/object-storage/1/main.tf): a bucket with the same name as in `aws`: private, with versions, in one region. Settings `expire_noncurrent_days`, and `soft_delete_days`: for how many days Google keeps what was deleted |
| `access` | `gcp` | [`1`](../../terraform/modules/gcp/access/1/main.tf): a grant on one bucket, of one of two roles, to one ServiceAccount |

Those for `aws` and `gcp` are unproven: no account of AWS and no project of Google Cloud has seen them. What they declare is compared with `terraform/tests/`, by a
provider that asks nobody.
