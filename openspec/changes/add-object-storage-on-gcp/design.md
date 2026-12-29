# Design

Decisions as for AWS. What is different, and only that.

## Resources

| | Terraform, `google_*` | Crossplane, `*.gcp.m.upbound.io` |
|---|---|---|
| Storage | `storage_bucket` | `Bucket` |
| Access | `storage_bucket_iam_member`, one or two | `BucketIAMMember` |

A bucket has all its settings in one resource: uniform access, public access prevention *enforced*, versioning, expiry of former versions, a location that is one region, and soft delete with the days of the plan. The API accepts plain HTTP by default. The bootstrap sets the policy `storage.secureHttpTransport` on the project, and the scenario tries it.

Settings of an offering: `expire_noncurrent_days` from 1 to 365; `soft_delete_days` from 7 to 90. Google allows 0; an offering does not, because a writer can delete versions here (see [Access](#access)).

- **Name**: as on AWS, `a2p-os-<name>-<uid12>`. Names are global here too, and a name says nothing about the project. Google's provider for Crossplane adopts a bucket of that name in *any* project that lets it (read in its source: it only records the number of the project). Somebody who reads the merge request could make it first and get the agent's objects. So the number of the project and the label with the `uid` are part of the evidence: a bucket
  without the placement's number is `failed`, never `ready`, and the job that checks a grant refuses it too, for which it gets `get` on `Bucket`, as `find` does for Terraform.
- **Soft delete** keeps deleted objects, and the bucket itself, for its days. A release is `released` when the bucket is deleted; `remains` says that Google keeps it for these days, and until when.
- **An absent location** would mean the multi-region `US`. The module refuses an offering whose placement has no region, and states it in each file.

## Access

The member is the principal of the ServiceAccount:

`principal://iam.googleapis.com/projects/<number>/locations/global/workloadIdentityPools/<pool>/subject/ns/<namespace>/sa/<name>` for GKE, and `…/subject/system:serviceaccount:<namespace>:<name>` for a pool that trusts another cluster.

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
| No account keys, no HMAC keys | Policies `iam.disableServiceAccountKeyCreation`, and `storage.restrictAuthTypes` for signatures with an HMAC key |
| Two trust domains | Two projects, because one pool gives the same identity to the same names in all its clusters |

The conditions are in the policy of the project, on which `a2p-apply` has no right: it cannot take one off itself. It chooses *whom* it gives one of the two roles, and no condition limits that. So a stolen `a2p-apply` can open the buckets of its placement to anyone; `iam.managed.allowedPolicyMembers` closes that, for an administrator who can list all members of the project. The documentation says so.

Deleted pools and custom roles keep their ids for about a month. A second bootstrap of one project in that time has to bring them back first.

Crossplane: the provider's identity impersonates `a2p-crossplane` of each placement. Google's provider has no source for a token per namespace, as AWS's has. So placements of one cluster are separated by who may write a `ProviderConfig`, not by the cloud. `spec.forProvider.project` can name another project: the rights of the identity are the boundary, and the chart states the project.

## Evidence, failure, release

As on AWS, with one bucket resource instead of seven. A full bucket: the API refuses. Changed permissions act within minutes, sometimes more than seven.

## Security

The table of AWS, line by line, with the means above. Three more lines: a bucket of that name in a foreign project, open to everyone and made before the merge, is used by no engine; a ServiceAccount with the same names in a cluster of another project is refused; a federated token used after a release is refused after the time that is measured.

## Migration and compatibility

New modules and one offering. Nothing that exists changes. The requirement about versions in `capacity-access` is rewritten so that both clouds keep it; on AWS nothing becomes weaker, because its own scenario stays.

## Tests

As for AWS: validation, mocked `terraform test`, golden manifests, conformance; then the scenario `gcp`, for each engine, with the comparison.

## Acceptance

1. All points of AWS's acceptance, on GCP, with both engines.
2. The requests of the scenario `gcp` are those of `aws` but for the plan: the diff of both lists of steps is one word.
3. `internal/capacity`, `internal/server` and `internal/store` were not changed for GCP, or each change is justified in the notes of the bead.
