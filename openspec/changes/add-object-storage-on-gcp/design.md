# Design

Decisions as for AWS. What is different, and only that.

## Resources

| | Terraform, `google_*` | Crossplane, `*.gcp.m.upbound.io` |
|---|---|---|
| Storage | `storage_bucket` | `Bucket` |
| Access | `storage_bucket_iam_member` | `BucketIAMMember`, whose object has the role in its name |

A bucket has all its settings in one resource: uniform access, public access prevention *enforced*, versioning, expiry of former versions, a location that is one region, and soft delete with the days of the plan. The API accepts plain HTTP by default. The bootstrap sets the policy `storage.secureHttpTransport` on the project, and the scenario tries it.

Settings of an offering: `expire_noncurrent_days` from 1 to 365; `soft_delete_days` from 7 to 90. Google allows 0; an offering does not, because a writer can delete versions here (see [Access](#access)). The root module and the chart refuse other values too, because a person can write a file. On AWS that is not needed: S3 itself refuses 0 days.

- **Name**: as on AWS, `a2p-os-<name>-<uid12>`. Names are global here too, and a name says nothing about the project. Google's provider for Crossplane adopts a bucket of that name in *any* project that lets it (read in its source: it only records the number of the project). Somebody who reads the merge request could make it first and get the agent's objects. So the number of the project and the label with the `uid` are part of the evidence: a bucket
  without the placement's number is `failed`, never `ready`, and the job that checks a grant refuses it too, for which it gets `get` on `Bucket`, as `find` does for Terraform.
- **Soft delete** keeps deleted objects, and the bucket itself, for its days. A release is `released` when the bucket is deleted; `remains` says that Google keeps it for these days, and until when.
- **An absent location** would mean the multi-region `US`. The module refuses an offering whose placement has no region, and states it in each file.

## Access

The member is the principal of the ServiceAccount:

`principal://iam.googleapis.com/projects/<number>/locations/global/workloadIdentityPools/<pool>/subject/ns/<namespace>/sa/<name>` for GKE, and `…/subject/system:serviceaccount:<namespace>:<name>` for a pool that trusts another cluster.

Google refuses a subject of more than 127 characters, and the longest names that a2p takes give 133. So the kind says what a provider refuses (`capacity.Cloud`), and a2p refuses it at the request: both names together have 97 characters at most, in GKE too, where 113 would do, since an agent does not see where it gets its access. The root module and the chart refuse such a pair in a file that a2p did not write: a grant to it would look right, and no pod could ever use it. In the same way a storage has no name with `google` in it, or the `g00gle` that Google names as an example. Of a name that is only similar, Google's own refusal is the answer.

| Role | Roles of Cloud Storage |
|---|---|
| `read-only` | `storage.objectViewer` |
| `read-write` | `storage.objectUser` |

`objectUser` can delete former versions, which a writer on AWS cannot. A custom role without that is not possible: deletion of an object and of a version is one permission. The specification of the kind says that a writer cannot delete versions; on GCP soft delete is what an error is undone with. So the requirement becomes: *what a
writer deletes can be brought back for the time that the plan states*, by the platform. This is a real difference, and the plan says it.

Connection: `{"interface": "gcp-principal", "attributes": {"audience": "//iam.googleapis.com/projects/…/providers/…"}}`. On GKE a pod needs nothing; elsewhere it needs a configuration file without a secret, which the documentation shows.

## What a project gives

`terraform/bootstrap/gcp`: two pools with one provider each, GitLab and the clusters, with the audiences of the jobs (`run-terraform-per-capacity`); for a GitLab or a cluster that Google cannot reach, its public keys are uploaded; a state bucket; the service accounts `a2p-plan`, `a2p-apply` and, for Crossplane, `a2p-crossplane`; two custom roles for each, one for the project and one for the buckets of a2p; the policies of the project. For clusters of GKE the pool of the workloads is Google's own.

The project must be in an organisation, and its administrator needs the right to write policies there: Google keeps custom constraints nowhere else. Without an organisation the last three lines of this table have no means, so the bootstrap refuses it.

| Limit | How |
|---|---|
| Only `main` applies, and only this placement | The provider accepts tokens whose `job_project_id` is that of the project of requests, and maps `attribute.grant` to audience, `ref_protected` and `ref` together. `a2p-apply` can be used by the exact value for its audience on protected `main`; `a2p-plan` by the audience for planning, on any branch |
| Whose job it is, in Google's audit log | `google.subject` is `job:` and the number of the job. Not GitLab's claim `sub`: it has the name of the branch, and Google refuses more than 127 characters |
| Only a2p's buckets | The custom role for buckets is bound with a condition on the name of the resource. The right to create knows no name: a custom constraint of the organisation refuses every bucket of the project whose name begins with neither `a2p-os-` nor `a2p-state-`, or that is in another region |
| Only listed grants | Setting the policy of a bucket is in the custom role; the condition on `iam.googleapis.com/modifiedGrantsByRole` allows two roles. Google documents that attribute for Cloud Storage in the policy of a project; the scenario tries it |
| No plain HTTP | Policy `storage.secureHttpTransport` |
| No account keys, no HMAC keys | Policies `iam.disableServiceAccountKeyCreation` and `iam.disableServiceAccountKeyUpload`, and `storage.restrictAuthTypes` for signatures with an HMAC key |
| No rights by a basic role | Google gives Viewers, Editors and Owners of a project rights on each new bucket. `iam.automaticIamGrantsForDefaultServiceAccounts` makes no default account an Editor. That nobody else is one, an administrator looks at |
| Two trust domains | Two projects, because one pool gives the same identity to the same names in all its clusters |

The conditions are in the policy of the project, on which `a2p-apply` has no right: it cannot take one off itself. It chooses *whom* it gives one of the two roles, and no condition limits that. So a stolen `a2p-apply` can open the buckets of its placement to anyone; `iam.managed.allowedPolicyMembers` closes that, for an administrator who can list all members of the project. Both engines look only at their own grant on a bucket, so a2p sees no other. Google's audit log has each change of a policy, with the account and the job behind it. The documentation says so.

A deleted pool or provider keeps its id for 30 days, and can be brought back for as long. A custom role can be brought back for 7 days only, and its id is free after up to 44. So a second bootstrap of one project brings them back first, or, for the roles, waits.

With `crossplane = true`, the project also trusts the provider of Crossplane, see [Crossplane](#crossplane).

## Evidence, failure, release

As on AWS, with one bucket resource instead of seven. A full bucket: the API refuses. Changed permissions act within minutes, sometimes more than seven.

## Crossplane

As [run-crossplane-on-aws](../run-crossplane-on-aws/design.md): one Application for each Capacity, in `capacity/crossplane-gcp/<placement>/<kind>/<name>.json`, whose chart has the managed resources and the same three jobs. What is different:

### What was tried

Nothing was tried on Google. The packages are `provider-family-gcp` and `provider-gcp-storage` 3.2.0. Their definitions and their source were read, and Terraform's provider for Google 8.12.0, on which they are built, ran against a stand-in for the token service and for Cloud Storage. That
proves what this provider sends and what it reads back, and nothing about Google.

| Question | Found |
|---|---|
| Does the provider take a credential configuration of the type `external_account` where a key would be? | Yes. It exchanged the token of the file, called the impersonation with the result, and made a bucket and a grant as the account. `Filesystem` gives the content of the file to it as it is |
| Another role of a grant | Every field of a grant is one that needs a new grant. Terraform replaces it. Crossplane refuses for ever: "cannot change the value of the argument" |
| The name of a grant for Crossplane | `b/<bucket>/<role>/<member>/<title>/<description>/<expression>`. Without it, an object that was never read counts as one that does not exist, and goes at once |
| What a bucket says of its project | Only `projectNumber` is Google's. `project` is what was asked for |
| The rule that ends unfinished uploads | Comes back with `withState: ANY`, which nobody asked for |
| The version of `Bucket` | `v1beta2`. The cluster keeps `v1beta1`, and the provider translates: without its pod nobody can read one, and the phase is `unknown` |
| `--skip-default-tags` | This provider has none, and adds no label of its own. It has `--no-enable-secret-cache` and `--poll` |

### The file and the charts

- **Values**: those of AWS, and `softDeleteDays` for a storage. `account` is the id of the project. `number` is its number, and `audience` is what the agent is told. The admission policy lets a value be one word, so the audience of a pool is `NUMBER.POOL.PROVIDER` there, and that of GKE is as it is.
- **The pool** whose pods are meant is a file of the chart, `platform/access-gcp/files/pools/<placement>`. No request may choose it. The pool has the number of the project in its name, and an access whose file has another number is not rendered: the job compares the bucket with that number.
- **The object of a grant** has the role in its name: `a2p-acc-<name>-read-only` or `a2p-acc-<name>-read-write`. So another role is another object. Argo CD makes it and then removes the former one, `PruneLast`, so the pods always have one. As long as both are there, or the former one only, the Capacity is not `ready`. This holds within one cluster: when it is lost in between, the new one makes only the object of the new role, and the grant of the former one stays at Google unseen. The recovery has a step for it.
- **The chart states the external name** of a grant, so that a new cluster finds it before a release can remove its object.
- **The script of the jobs** is the same file for both clouds. It knows Google by `NUMBER`, which only these charts give.

### Identity

Google's provider has no source for a token of each namespace, as AWS's has. So its own ServiceAccount, `provider-gcp-storage` in `crossplane-system`, is known to each project. The bootstrap makes a pool `a2p-crossplane` that knows only this subject, with the audience `a2p-crossplane`, and it may impersonate the account `a2p-crossplane`, which has the rights of `a2p-apply` on buckets, without the states and without the names of the whole project.

The `ProviderConfig` `place` of a placement names a file, `/var/run/a2p/gcp/<placement>.json`: a credential configuration without a secret, which says how the token becomes the account. The files are the ConfigMap `gcp-places` in `platform/gcp-provider/`, one key for each placement. The pod has it in one directory with one projected token.

Placements of one cluster are separated by who may write a `ProviderConfig`, and not by the cloud: the provider can be each `a2p-crossplane`. `spec.forProvider.project` can name another project: the rights of the identity are the boundary, and the chart states the project.

For GKE, the issuer of the cluster has to be given for this pool, though the pods of an access need none: Google's own pool knows ServiceAccounts, and has no condition.

### Evidence

The table of AWS, and before "`Ready` is not `True`":

| Crossplane says | State | Health |
|---|---|---|
| `status.atProvider.projectNumber` is not the `number` of the placement | `matching` | Broken |
| `status.atProvider.labels` has another id or owner | `matching` | Broken |
| The object of the other role is there | `different` | |

The first two are about a bucket that somebody else made. The provider takes it over, and with rights on it writes the labels too, so the number is what counts. The labels are only seen until then: in the project of the placement, a file with the name and the id of a bucket that Terraform made, or that another file had, gets the bucket within moments. Only the review of a file that a2p did not write prevents that, as on AWS. The job `begin` of an access waits until the bucket of its service was read, and refuses one with another number or another id. So nobody gets a grant on a bucket of a stranger.

A bucket can also go, and somebody else makes one of its name. The access reads the bucket too for that reason, and is Broken with it. Terraform reads by the name alone as well: what `find` does not list in the project any more is `different`, no change of it is applied, and a release forgets it instead of deleting it. Crossplane goes on writing to such a bucket if its owner lets it.

The messages with the name of the placement, the project or its number are for the log, those of an access too: its connection does not say the project, as the name of a role on AWS does.

### Release

As on AWS. The jobs compare the project of the `ProviderConfig` with that of the file. They cannot see the account in the file of the ConfigMap. That does no harm here: names of buckets are those of the whole world, so an identity of another project is refused, and never told that there is none.

## Security

The table of AWS, line by line, with the means above. Three more lines: a bucket of that name in a foreign project, open to everyone and made before the merge, is used by no engine; a ServiceAccount with the same names in a cluster of another project is refused; a federated token used after a release is refused after the time that is measured.

## Migration and compatibility

New modules and one offering. Nothing that exists changes. The requirement about versions in `capacity-access` is rewritten so that both clouds keep it; on AWS nothing becomes weaker, because its own scenario stays.

## Tests

As for AWS: validation, mocked `terraform test`, golden manifests, conformance, and for Crossplane the scenario `crossplane-gcp-offline` on the local cluster, without an answer of Google. That scenario writes the state of a bucket by hand, because an access waits for it. Then the scenario `gcp`, for each engine, with the comparison.

## Acceptance

1. All points of AWS's acceptance, on GCP, with both engines.
2. The requests of the scenario `gcp` are those of `aws` but for the plan: the diff of both lists of steps is one word.
3. `internal/capacity`, `internal/server` and `internal/store` were not changed for GCP, or each change is justified in the notes of the bead.
