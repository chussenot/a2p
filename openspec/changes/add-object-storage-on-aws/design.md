# Design

Decisions: [ADR-0020](../../../docs/explanation/decisions/0020-terraform-per-capacity.md), [ADR-0022](../../../docs/explanation/decisions/0022-cloud-identities.md). The walk through both kinds: [scenarios A and E](../../../docs/explanation/run-plane/scenarios.md).

## Kinds

`object-storage`, version `2027-01-01`, prefix `os`, `connects_by: access`, one parameter `plan`, immutable. No plan is in the code: without an offering the kind is not listed.

`access`, version `2027-01-01`, prefix `acc`:

| Parameter | |
|---|---|
| `service` | The id of a Capacity of a kind with `connects_by: access`. Immutable |
| `namespace` | A Capacity of the kind `namespace`. Immutable |
| `service_account` | The name of a ServiceAccount in it, a DNS label. Immutable |
| `role` | `read-only` or `read-write`. Can be changed |

References, `in_use` and their refusals are those of an attachment, with the same code. Two living grants for the same service, namespace and ServiceAccount are refused with `invalid_parameters`: their roles would add up. The placement and the module of a grant are those of its service: the operator declares an offering of `access` for each placement and module that offers a storage, `{"kind": "access", "module": "terraform-aws", "placements": ["aws-dev-eu"], "settings": {"root_module": 1}}`, and the server does not start without it (`add-offerings-and-placements`). `Order.Service` has the service's `uid`, and so has the file.

**A namespace that changes hands.** A grant names a ServiceAccount in a namespace, and a namespace can be taken off `main` by hand, after which its name is free. Whoever got it would have the grant. So a creation of a namespace is refused while a living `access` names it, and the module reads the namespace, live, in each observation of an `access`: another owner, or none, makes the grant `different`, and so `drifted`, until the platform removes it. It counts only while the file of the grant is on `main`: a grant can end while its namespace lives.

Buckets are named `a2p-os-<name>-<uid12>`, and roles `a2p-acc-<name>-<uid12>`, where `uid12` is the first 12 hexadecimal digits of the `uid`, after `cap-`. The longest name has 60 characters, of the 63 that a bucket can have. So a later Capacity of the same name never meets what a former one left. Names of buckets are shared by all accounts in the world, and this one can be read in the merge request before the bucket exists. Somebody who takes it
in their own account stops one request, and gets nothing: the execution finds a bucket that is not in the account of the placement or has another `uid`, and fails.

Connections:

```json
{"interface": "s3", "attributes": {"bucket": "a2p-os-stems-3f9a1c20b7e4", "region": "eu-west-1"}}
{"interface": "aws-role", "attributes": {"role_arn": "arn:aws:iam::111122223333:role/a2p/dev/a2p-acc-encoder-77b0e4159c2d", "audience": "sts.amazonaws.com"}}
```

Both are made from the order and the placement, so they are known before the resource exists, as for every other kind. The module `terraform-aws` makes them, and its resources are those of the newest document that counts: a scheduled look after a successful apply is newer than that, and a look that failed says nothing. After a release without any document, the bucket or the role is reported as still there, for nobody has said that it is gone. The number of the account is in the second: STS needs it, and it is no secret.

## Resources

| Root module | Resources |
|---|---|
| `object-storage` | Bucket; ownership enforced; public access blocked; SSE-S3; versioning; a lifecycle rule that removes former versions after `expire_noncurrent_days`, delete markers that stand alone, and aborted uploads after 7 days. No bucket policy |
| `access` | Role with the trust policy and the boundary; its one inline policy; the two resources that keep others off the role (`aws_iam_role_policies_exclusive`, `aws_iam_role_policy_attachments_exclusive`) |

Settings of an offering: `expire_noncurrent_days` from 1 to 365.

Both have the tags `a2p:uid`, `a2p:owner`, `a2p:capacity`, `a2p:placement` and `managed-by`. `find` lists buckets by the exact name and roles by the path of the placement and the exact name, reads the tags of the first with the tagging API, and compares the region of the provider with that of the placement. It does not look for the settings of a bucket or the policy of a role: they are made again with the same content when a state was lost.

**Who issues the tokens of the pods** is in the pipeline's description of the placement, `"workloads": {"issuer": "https://…"}`, and reaches the root module from there. It is not in the file: a merge request to the requests' project must not choose whom a role trusts. The files are in `capacity/terraform-aws/<placement>/`.

The order in which a cloud forgets is not certain: AWS may still list for a while a bucket that was removed. So after a removal `a2p-terraform` asks five times, ten seconds apart, before it says that something still exists.

The policy of `read-only`: `s3:ListBucket`, `s3:GetBucketLocation` on the bucket, `s3:GetObject`, `s3:GetObjectVersion` on its objects. `read-write` adds `s3:PutObject`, `s3:DeleteObject`, `s3:AbortMultipartUpload`, `s3:ListMultipartUploadParts`. Not `DeleteObjectVersion`: who can write can also delete, and versions are what
an error can be undone with. Every statement has the conditions `aws:SecureTransport` and `aws:ResourceAccount`: no workload can use a bucket without TLS, or one of another account. That is why no bucket policy is needed, and a2p's roles do not get the right to write one.

### A release

The bucket has no `force_destroy`. S3 refuses to delete one with objects, versions or delete markers: the phase is `failed` with `release_failed`, and the message says that the storage is not empty. The root module forgets all settings (`root.json`), so that the bucket keeps its protection and its expiry rule while it waits.

A release is refused while an `access` names the storage, by a2p at the acceptance and by `a2p-terraform` for a merge request that a2p did not make. So afterwards no workload can delete anything. How it gets empty:

1. **By the agent, before.** It deletes its objects, releases its accesses, then the storage. The expiry rule removes the versions after the days of the plan, and the daily `finish` ends the release, without a person.
2. **By the platform.** A documented procedure for an administrator of the account, who asks the owner first. a2p's roles cannot delete a version.

The merge request of the release says both.

## What an account gives

`terraform/bootstrap/aws` is applied once per account by its administrator, with their own credentials, never by a pipeline of a2p. One account has one placement: the names of buckets do not say whose they are, so nothing would keep the
roles of two placements apart. Its output is the document that the pipeline needs of the placement.

| Resource | |
|---|---|
| Two OIDC providers | GitLab's issuer; the cluster's issuer |
| State bucket | Versioned, encrypted, private, native locks (`use_lockfile`, which is off by default), for the two roles only |
| Role `a2p-plan` | Trusts jobs of the requests' project, on any branch, with the audience `a2p:<placement>:plan`. Reads configuration of the kinds of resource, and the state. May read no object of an agent's bucket and no secret |
| Role `a2p-apply` | Trusts protected `main` of that project with the audience `a2p:<placement>:apply`. Creates and changes buckets named `a2p-os-*` and roles under the path `/a2p/<placement>/`, only with the boundary, and only in its own account (`aws:ResourceAccount`). No bucket policy, no user, no key, no other service |
| Policy `a2p-boundary` | The most that any role made by a2p can do: the object actions above on `a2p-os-*`, from the account itself |

`a2p-apply` cannot change the boundary, itself, the providers or the state bucket's policy. To *make* a bucket needs only the name and the region (`aws:RequestedRegion`): it cannot be made in another account, and what `aws:ResourceAccount` is for a bucket
that does not exist is not documented.

The life of both kinds was run with both roles against moto, with an evaluator of our own for the actions, the resources and the conditions of these policies, written from AWS's documentation: moto checks only actions by itself. Nothing that the life needs was refused, and all that the table denies was: the objects of an agent's
bucket, a bucket policy, a bucket or a role outside the names, a user, a key, a change of the boundary or of these roles, and a write of the state by `a2p-plan`. The one refusal on the way is `iam:GetUser`, which the provider asks once for the account and does without. **This finds a right that was forgotten. It proves nothing about AWS**, whose own evaluation and trust policies only an account can show (`a2p-45r.6`).

**What it can do if it is taken over.** It writes the trust policies of the roles it makes, and AWS has no condition that limits those. So it can make a role that somebody outside trusts, and through it read and write every bucket of this placement: the boundary limits which data, not to whom. This is the limit of least privilege here, and the reason for one account per trust domain. Where the
account is in an organisation, a resource control policy that refuses principals from outside closes it; `prepare-production` asks for it.

GitLab's token: a self-managed GitLab gives AWS `sub` and `aud` only, so the project puts `job_project_id`, `ref_type`, `ref` and `ref_protected` into `sub`, and the definition of each job names its placement and command in `aud` (`run-terraform-per-capacity`, which also says why `project_id` is not enough). The trust policy of `a2p-apply` tests both for the exact value; that of `a2p-plan` tests the audience for the exact value, and of `sub` the project only, by a pattern that ends with the separator after the number, because `4*` would be project 40 too. If AWS cannot reach the issuer, both documents of it are published in a bucket and GitLab names that address as its issuer; the same is done for the
cluster's keys. The bootstrap takes the addresses as variables.

## Identities at work

```mermaid
sequenceDiagram
    participant J as Job apply, main
    participant S as AWS STS
    participant P as Pod of the agent
    participant B as Bucket
    J->>S: token of GitLab, role a2p-apply
    S-->>J: one hour
    J->>B: create, configure
    P->>S: token of its ServiceAccount, its role
    S-->>P: one hour
    P->>B: put, get
```

The pod needs `AWS_ROLE_ARN`, `AWS_WEB_IDENTITY_TOKEN_FILE` and a projected token for the audience. The documentation has the few lines of YAML. a2p writes nothing into the namespace.

## Security

| Attempt | Must fail because of |
|---|---|
| A job of a fork, for a merge request from `root/a2p` into it, takes `a2p-plan` with the right audience | The number of the job's project in `sub` |
| A plan job of a branch takes `a2p-apply` | Its `sub` is not that of `main`, and its audience is that for planning |
| The scheduled look, on `main`, takes `a2p-apply` | Its audience |
| A job of another placement takes `a2p-apply` of this one | Its audience |
| A file on `main` grants the storage of another agent, though a2p would have refused it | The program: the files of the service and of the namespace must be on `main` with the same owner |
| `a2p-apply` makes a role without the boundary, or removes one | Condition on `iam:PermissionsBoundary`, denial |
| A pod of another namespace, or another ServiceAccount, takes the role | Trust policy, exact `sub` |
| Another bucket with a granted role | Its inline policy |
| Public access is opened with the agent's role | No right to change the configuration |
| An object is read with the granted role over plain HTTP | The condition in its policy |
| `a2p-apply` writes a bucket policy | No such right |
| An agent asks for access to another agent's bucket | Refused before anything is written |
| Someone takes a bucket's name, before or after | Account and `uid` are compared before it is used; roles reach their own account only; no name is used twice |
| A namespace of a grant comes to another agent | Refused at the acceptance; seen as `drifted` when it was merged without a2p |
| A file is removed from `main` while an `access` names the storage | `plan` and `apply` refuse it |

Each line is a check in the scenario `aws`.

The check of owners is made by `a2p-terraform`, in `plan` and in `apply`, for every kind with references: a2p checks at the acceptance, and a merge request that was made or reopened without a2p would pass otherwise. An attachment has this check in the cluster today.

## Failure and recovery

[The table of scenario A](../../../docs/explanation/run-plane/scenarios.md#a-object-storage-on-aws), and those of `run-terraform-per-capacity`. For a grant: when its bucket is gone by hand, the role stays and is useless; the grant is `ready` and the bucket `drifted`.

A release of a grant removes the policy, then the role. The documentation states the time measured in the scenario, and that AWS promises none.

## Migration and compatibility

New kinds in `2027-01-01` only. Nothing for others. Without an offering, no agent sees `object-storage`, and `access` is refused for lack of a service.

## Tests

- Without a cloud, on each change: `terraform validate`, and `terraform test` with a mocked provider for what the modules *declare*; the policies as golden files. This proves no behaviour of AWS.
- By hand, while the modules were written: the program against [moto](https://docs.getmoto.org/), which imitates the API. It found four faults that the tests above cannot see. It proves no behaviour of AWS either: it checks no policy, takes no lock on names, and lost the tags that the provider sends with the creation of a bucket.
- With a cloud, by hand: `scripts/e2e.sh aws`, which makes its own names, removes what it made, and ends with a list of what it left.

## Acceptance

All with real AWS:

1. An agent gets `standard` and an access, and its pod in the local cluster puts, lists, gets and deletes an object, with no key anywhere.
2. The table of security, line by line.
3. The plan's expiry is changed by the operator: an existing bucket keeps its own; the refresh finds public access that was opened by hand, and a second policy on a granted role.
4. The release of a bucket with an overwritten and a deleted object fails, loses nothing, and leaves public access blocked, encryption and the expiry rule as they were. After an administrator emptied it, the next `finish` ends the release.
5. The apply is killed between two resources, and converges when run again.
6. The database of a2p is lost and imported: both Capacities are back.
7. The pipelines' list of placements gets a wrong account: a release fails, and the storage is as it was.
8. The access is released: the time until a running pod gets 403 is measured ten times and written down.
9. The schedule is stopped and `evidence_max_age` is its least, 10 minutes: then both Capacities are `unknown` with `evidence_stale`, and as before after the next `refresh`.
