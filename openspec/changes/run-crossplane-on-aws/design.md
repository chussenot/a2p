# Design

Decision: [ADR-0021](../../../docs/explanation/decisions/0021-crossplane-by-chart.md). Facts about Crossplane 2.5 and its providers: [Engines and clouds](../../../docs/explanation/run-plane/clouds.md#crossplane).

## What was tried

On a cluster of its own, with Crossplane 2.5.0, the providers 2.11.0, Argo CD 3.6.7 and a simulated S3, IAM and STS (moto). That proves how these programs work with each other and nothing about AWS.

| Question | Found |
|---|---|
| Memory | Each provider has 350 to 420 MiB at rest and up to 930 MiB while it starts, and there are three: S3, IAM and the family's, which has the configurations. The API server grows by some 400 MiB. So the local platform does not have them by default |
| Definitions | 96 in the packages, 13 in the cluster with the policy of activation. The chart's policy that activates everything has to be left out: `provider.defaultActivations` is empty |
| `revisionActivationPolicy: Manual` | Not what it seems: a new version takes the former one out of service at once, whatever the policy says, and is not in service itself. Any change of the `Provider` counts as one. So the policy is `Automatic`, and what is activated is what is merged, with its fixed version |
| The family's package | Crossplane installs it by itself as a dependency, named `crossplane-contrib-provider-family-aws`. The platform states it with that name, else there are two |
| Token of a ServiceAccount of the placement | Works. The name of a provider's own ServiceAccount changes with each revision, unless a `DeploymentRuntimeConfig` gives it one, which the right to make the token needs |
| Rights of a provider in its cluster | Crossplane gives each every verb on all Secrets and ConfigMaps. See Security |
| `Synced` | Says no generation after an operation in the background, which is each creation, and Crossplane then never adds it: a condition that says the same but for the generation counts as equal. See Evidence |
| `external-create-succeeded` | Written when a creation begins, so that a refused one has it too, and a new one with each attempt |
| Deletion | Argo CD waits for the managed resources, then runs the `PostDelete` job. An empty bucket ends within 10 seconds. A full one stays with its five settings and ends by itself once it is empty |
| Finalizer that the chart states | Kept. Without a provider, and with one that has no token, a release waits and the bucket lives; it goes on when both are there |
| Release during a synchronization | Argo CD ends the synchronization first, with its attempts: five take up to 5 minutes. With a provider that is away it has no end, and the release waits |
| Definitions that are missing | The first job waits for them, and the resources need `SkipDryRunOnMissingResource`, else Argo CD does not begin |
| Something made by hand | The provider looks every 10 minutes, so S3's gets `--poll=1m`. A bucket that was deleted by hand comes back without versioning until its settings are looked at next, and they say meanwhile that all is well |

## The file

`capacity/crossplane-aws/<placement>/<kind>/<name>.json`: the Application of format 2 of `argocd`, with the chart `platform/object-storage-aws` or `platform/access-aws`, the project of the placement, and as values the name, the owner, the settings, the account and the region.

It has the five attempts of an attachment. The admission policy on requested Applications (`add-offerings-and-placements`) gets its project, its two charts, their revision and the keys of their values. Images are constants of the charts, so a file cannot replace the jobs below. The issuer whose tokens a role trusts is a file of the chart, one for each placement: no request may choose it.

## The charts

| Chart | Managed resources, `*.aws.m.upbound.io` |
|---|---|
| `object-storage-aws` | `Bucket`, `BucketOwnershipControls`, `BucketPublicAccessBlock`, `BucketServerSideEncryptionConfiguration`, `BucketVersioning`, `BucketLifecycleConfiguration` |
| `access-aws` | `Role`, `RolePolicy` |

- Each has `managementPolicies` without `LateInitialize`: what Git does not state is not filled in, so Argo CD has nothing to compare against.
- Names, tags, settings and policies are those that Terraform's root module gives: a test compares both.
- The three jobs and their script are the same file in both charts.
- `Bucket` has no `forceDestroy`. The five settings have no `Delete` in their `managementPolicies`: when their objects go, the settings stay on the bucket and end with it. So there is no order to keep between them. Sync waves would not do: Argo CD creates from the lowest wave and deletes from the highest, so the bucket would be first in both or last in both.

## Identity

Each provider has a ServiceAccount of its own with a fixed name, which may do nothing in AWS. A placement's `ProviderConfig` says which role to take, with the token of a ServiceAccount of that namespace, as the provider supports since 2.11. The role `a2p-crossplane` of the bootstrap, made with `crossplane = true`, trusts
that ServiceAccount and has the rights of `a2p-apply` on buckets and roles, without the states and without the names of the whole account. The namespace has nothing that runs: a pod in it could use that ServiceAccount, so its `AppProject` and its RBAC allow no pod, no job and no token, but to the provider.

Only the platform writes a `ProviderConfig`. The `AppProject` of a placement allows the eight kinds of the charts in this one namespace, the jobs of the charts in the namespace for jobs, and nothing else.

## Evidence

Execution is that of `argocd`: the parent Application delivered the file, then the Application synchronised it. While a managed resource is absent and the Application is still at work, the phase is `provisioning`, and `failed` when it gave up: only what is absent after that has `drifted`. Resources are the managed resources, read live by the names the chart gives:

| Crossplane says | State | Health |
|---|---|---|
| No such object | `absent` | |
| `spec.forProvider` differs from what the file means, or it is being deleted | `different` | |
| It is paused | `matching` | Broken |
| `Synced` is `False` | `matching` | Broken, with the message |
| `Synced` is for a former generation or is not there, or `Ready` is not `True` | `matching` | Pending |
| `status.atProvider` has the ARN of a role in another account | `matching` | Broken, with both ARNs |
| `status.atProvider`, what the provider last read in AWS, differs from what the file means | `matching` | Pending |
| None of these | `matching` | Working |

`Synced` alone does not say that a change was made, because it can be without a generation. That AWS has what the file means does.

What the file means for both is in Go, as for `gitlab-group` today, for the fields that carry a promise: encryption, versioning, expiry, the access block, the policy, the trust, the tags with the id and the owner, and the ARN of a role, which has the account. The others are Argo CD's to compare.

As long as the bucket or the role does not work, the others wait for it: their own errors say only that it is not there.

- **A bucket that was made again.** When someone deletes a bucket, Crossplane makes an empty one, and everything is `ready`. When the bucket works, the module puts the time at which it was made among the evidence, `crossplane.io/external-create-succeeded`. When another one is found without a change of the file, the event `capacity.observed` of that look says `recreated` in its data, which needs no new type, and the
  message of `Available` says so until the next change. The time is compared with the last one that a2p has seen, so a bucket that was removed while the cluster was being built again is found only if a2p had one from before.
- **The namespace of a grant.** For an `access`, the module also reads the owner of the namespace that it names, live, as with Terraform (`add-object-storage-on-aws`).
- **What an agent reads.** A message of Argo CD or Crossplane that names the placement or the account goes to the log of a2p, and the agent reads that the owner has it: no agent learns where its storage is. For an `access` it reads all, because the name of its role has both.
- **Paused.** An object with the annotation `crossplane.io/paused` is Broken, "paused by the platform", as nothing keeps its promise.

A drift that Crossplane corrects between two observations is not seen, and is in the cloud's audit log. The documentation says so.

## Release

The file goes; the parent removes the Application; its finalizer removes the managed resources in the foreground; each keeps its own finalizer until AWS has deleted what it stands for. Then Argo CD runs a `PostDelete` hook, as it does for attachments today.

**That nothing is there proves nothing.** A cluster that was built again after the merge of a release has neither Application nor managed resources, though nobody told AWS to delete anything. And two facts from the source of both programs make the hook alone too little: Argo CD runs it as soon as it finds no object, also when there never was one, for example because the provider's definitions were missing; and Crossplane sets its finalizer only after it could read the resource in AWS, so an object that was never read vanishes at
once while its bucket lives. So the proof has three parts:

1. The chart states Crossplane's finalizer, `finalizer.managedresource.crossplane.io`, on each managed resource. Then none can go before the provider has seen that AWS has nothing.
2. The ConfigMap `a2p-<uid>` in `a2p-jobs-<placement>` says what this cluster has had: kind, name, owner, and `made`. A `PreSync` job compares the first three and fails when they are others, or when it says `ended`, before anything is applied: a Capacity ends once, and an owner does not change by a line in a file. A `Sync` hook, in the same wave as the managed resources, waits until all of them are there with their finalizer, and writes `made`. It is no `PostSync` hook: that would wait until they are healthy, and a creation that AWS refused could then never end by itself.
3. The `PostDelete` job compares again and turns `made` into `ended`. Without `made` it writes nothing, says so and ends well: if it failed, the Application would stay, and nobody could begin again.

The definitions of the provider can come after the Application, on a cluster that is being built: the `PreSync` job waits for them.

Each of these jobs also reads the placement's `ProviderConfig` and fails, when the account of its role is not the one in the file. After a removal it does not fail, because the Application would stay for ever: it writes why into the ConfigMap, as `refused`, the state stays `made`, and a2p gives the reason. Names of buckets are shared by all accounts, those of roles are not: with a role of the wrong account the provider would find no such role, and a grant would be said to have ended while the workload still has it. Meanwhile the provider makes the roles of all living grants in the other account, and they do not work, because their ARN is another one.

`released` needs the Application and the managed resources gone *and* the ConfigMap that says `ended` for this kind and name. a2p reads it by its name. They stay: a hundred bytes for a Capacity that was.

When the parent has carried out the removal and there is no proof, the phase is `failed` with `release_failed`, and the message says that this cluster never had the Capacity whole. The platform puts the file back with a commit on `main`, waits until the resources took over what exists, and removes it again. A file that the cluster refused from the beginning cannot be put back: for that one the platform looks into the account for the name, and writes the ConfigMap itself.

A full bucket keeps `Bucket` in deletion with `Synced=False`. That is a refusal of the cloud, so the evidence is an execution that failed, and the phase is `failed` with `release_failed`, as with Terraform. Crossplane goes on trying by itself, and the release ends when the bucket is empty.

**An absent file is a deletion here**, while Terraform needs a commit that removed it. There is also no plan that could refuse. So when somebody removes the file of a storage by hand while a grant names it, an empty bucket goes and a full one is refused by AWS; the grant then names a bucket whose name nobody gets again. If GitLab is restored to an older `main`, Argo CD would revoke newer grants and delete newer empty buckets. So the procedure for a restore of GitLab stops Argo CD's controller first, and compares `main` with the Applications of the cluster before it starts again: these are what it would remove, and each has its file in an annotation. `scripts/gitlab.sh missing` names them. A GitLab that lost its volume is filled by `scripts/gitlab.sh push`, which refuses a commit that lacks one.

## A placement

`scripts/placement.sh crossplane-aws NAME ACCOUNT ISSUER` writes its files, and refuses a name that exists: a name means one place for ever. They are reviewed and merged like any change. It is run twice, with a commit after each: a placement has the charts of a commit (`operate-control-plane`), and that commit must have the issuer already, because the chart of an access reads it from its own files.

| File | What it is |
|---|---|
| `platform/apps/aws-provider.yaml` | The Application of `platform/aws-provider/`: the three packages, a ServiceAccount with a fixed name for each, and the policy that activates the eight kinds. The first placement brings it, so that a platform without one has nothing of AWS |
| `platform/apps/placement-NAME.yaml` | The Application of the chart `platform/placement-aws`: both namespaces, the `ProviderConfig`, the rights, the `AppProject` |
| `platform/apps/a2p-placement-NAME.yaml`, `capacity/crossplane-aws/NAME/` | What agents request there, as for a placement of `argocd` |
| A line of `platform/a2p/applications.yaml` | The charts, the project and the revision that a requested Application may name |
| `platform/access-aws/files/issuers/NAME` | Whose tokens the roles trust |

- **Activation.** Crossplane's chart activates every kind of every provider, by a policy called `default`, and policies add up. So the chart activates none, and each provider's directory has a policy: `platform/gitlab-provider/activation.yaml` keeps the name `default`, which Argo CD then takes over, and `platform/aws-provider/activation.yaml` has the eight. A kind that was active once stays so (`state cannot be changed once it becomes Active`): a cluster from before keeps the definitions of GitLab that it has, and a new one gets the one that is used.
- **Nothing runs in `a2p-place-NAME`.** A quota of no pod, no job and no Secret holds also for whoever has rights in every namespace, as Argo CD has.
- **Both namespaces stay** when their Application goes: what is in them stands for what is in the cloud, or proves that it is gone.
- **`scripts/platform.sh down`** removes every Application, and with them what they made. As long as one is in an account of AWS, it stops before it removes anything.

## Failure and recovery

| What | Seen as | Recovery |
|---|---|---|
| The provider's pod is down | Conditions stay as they were. The provider's own health is not seen by this | An alert of the platform, `prepare-production` |
| AWS refuses | `degraded` with the message | Rights are corrected; the provider tries again by itself |
| The cluster is lost | `unknown` | A new cluster, `main`; the objects have their external names from the chart and take over what exists. They can only find a bucket of the same Capacity, because the name has a part of its `uid`. An ARN of a bucket does not say its account, so the role has the condition `aws:ResourceAccount` in each statement: AWS refuses it a bucket of somebody else, which is then an error and never `ready` |
| The cluster is lost with a release under way | `failed`, no proof of the end | The file is put back, then removed |
| etcd is restored to an earlier time | Capacities that were made since are made again and take over what exists; releases since are carried out again | None. Proofs that were lost concern releases that a2p has recorded as ended |
| A release is reverted while its bucket is in deletion | The object cannot be saved: Kubernetes ends it once the bucket is empty, and Argo CD makes it again, empty | The bucket's objects are safe as long as there are some. The platform removes the finalizer of the object, without deletion in AWS, sets the ConfigMap back to `made`, and Argo CD makes the object that takes the bucket over |
| An object removed by hand from the cluster | Argo CD makes it again; meanwhile the provider deletes the bucket if it is empty | As for a bucket deleted by hand |

## The same request, two engines

The scenario has one list of steps, and runs it with an offering bound to each engine. After each step the answers of the API are compared, without `observed_at`, names, and messages. A second table, for the documentation, has what does differ: times, evidence, what a drift does.

## Security

**Owner of a grant.** Terraform's program refuses an access whose service or namespace is not there with the same owner. Here the `PreSync` job of the chart of an access does it, before Argo CD synchronises anything: it reads the ConfigMap `a2p-<uid>` of the storage, not its Application, which a merged file can change, and the namespace, and fails unless the first says `made`, both have the owner of the access, and the storage's bucket is the one that the access names. It runs in a namespace
for such jobs, `a2p-jobs-<placement>`, where no role that can change a cloud can be had, with `get` on namespaces, on the managed kinds and the `ProviderConfig` in the namespace of the placement, and `get`, `create` and `patch` on ConfigMaps in this one. An admission policy could compare owners, and could not require that something exists. A file cannot leave the job out, because admission pins the chart and its revision.

A second policy that somebody put on a granted role by hand is found by Terraform and not by Crossplane, whose `Role` does not list what it did not make. Only an administrator of the account can do that. The documentation says so.

**A provider in its cluster.** Crossplane gives each provider every verb on all Secrets and ConfigMaps of its cluster, and has no setting for it. So whoever takes over one of these pods has the cluster, with the proofs above and the token of every ServiceAccount in it, and the roles of its placements. Therefore this cluster has nothing else that matters: neither a2p and its database, nor the services of another environment. The local cluster has all in one, and is for trying only.

Beside the table of `add-object-storage-on-aws`, which this engine must pass too:

| Attempt | Stopped by |
|---|---|
| A requested Application with a `ProviderConfig`, a `Secret` or another namespace | `AppProject` |
| A managed resource that names the `ProviderConfig` of another placement | It is namespaced |
| A merged file has the `uid` of another Capacity, and another owner | For one that this cluster made, the ConfigMap. For one that Terraform made, only the check of all files in the merge request (`run-terraform-per-capacity`), which refuses a file that a2p did not write, and the review: Crossplane takes over what has the name and compares no owner. The documentation says so |
| A merged commit changes the `uid` in the file of a Capacity, all of it or the end that is in no name of AWS | The admission policy: an Application keeps its `uid` |
| a2p reads a connection Secret | It has `get` on the managed kinds, and on ConfigMaps in the namespaces for jobs, only |
| A pod of the cluster asks for the placement's ServiceAccount token | RBAC: only the provider may, by name |

## Migration and compatibility

A new module; no format of another one changes. The offering `standard` changes its module by one line; living storage keeps `terraform-aws`, which therefore stays in the registry until the last one is released.

## Tests

Golden manifests of the charts; conformance; the table of evidence row by row with recorded objects; the names of both engines. `scripts/placement_test.sh` compares the charts with the files of the Terraform tests and with the objects that the module's tests have, runs the script of the jobs, and adds a placement to a copy of the repository. On the cluster without a cloud, `scripts/e2e.sh crossplane-aws-offline`: providers install, an object without a reachable cloud is `degraded`, not `ready`, the refusals of the table above, and a release without a proof. On AWS: the scenario, per engine.

## Acceptance

1. Every step of the scenario `aws` passes with Crossplane, and the comparison finds no difference in what programs read.
2. Public access opened by hand is closed within 15 minutes without anyone.
3. A bucket deleted by hand comes back empty, and the history says `recreated`.
4. The release of a full bucket is refused, with its protection in place, and ends by itself once an administrator emptied it.
5. A release is merged while the cluster is away; the cluster is built again: the phase is `failed`, not `released`, and the procedure ends it.
6. The provider and its objects are removed from the cluster without deletion, and `main` applied again: the same buckets, with their objects.
