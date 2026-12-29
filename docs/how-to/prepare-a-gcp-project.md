---
title: Prepare a project of Google Cloud
description: Give a2p's pipeline a place in a project of Google Cloud, without a key, and offer object storage and access there.
audience: maintainers
---

# Prepare a project of Google Cloud

**Unproven.** No project of Google Cloud has seen what is on this page. It was checked with a stand-in for Google, which looks at no condition of a grant and at no policy of an organisation.

This is for the administrator of the project. It is done once, with your own rights, on your machine. No pipeline does it, and what it gives to a2p's jobs does not let them change it. a2p itself gets nothing in the project
([why](../explanation/decisions/0022-cloud-identities.md)).

## Before you begin

- **A project for this placement alone**, in an organisation. What a job may do there reaches every bucket called `a2p-os-*` of the project, no bucket can have another kind of name or region afterwards, and nobody can make a key of a
  service account. So a second placement needs a second project, and other things need another one too.
- **Your rights**: Owner of the project, only [until this is applied](#take-off-the-basic-roles), and Organization Policy Administrator (`roles/orgpolicy.policyAdmin`) of the organisation, where Google keeps the rule for names. An Owner alone cannot apply this.
- **GitLab says which project asks**, by its number: the same settings as [for AWS](prepare-an-aws-account.md#before-you-begin). `main` of that project is protected, and no other branch is called so.
- **Google knows the public keys** of GitLab and of the cluster with the workloads. It reads them at the issuer. When it cannot reach one, upload them, and again whenever a key changes:

  ```bash
  export TF_VAR_gitlab_keys="$(curl -fsS https://gitlab.example.com/oauth/discovery/keys)"
  export TF_VAR_cluster_keys="$(kubectl get --raw /openid/v1/jwks)"
  ```

  For clusters of GKE in this project there is nothing to do. But to Google they are all one: pods whose namespace and ServiceAccount have the same names [are the same](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity#identity_sameness)
  in each of them, and have the same access. So keep no cluster there whose namespaces somebody else can name.

## Apply the bootstrap

1. Write what it needs into a file, which has no secret:

   ```bash
   cat >gcp-dev-eu.tfvars <<'END'
   account        = "example-a2p-dev"
   organization   = "123456789012"
   region         = "europe-west1"
   placement      = "gcp-dev-eu"
   gitlab_issuer  = "https://gitlab.example.com"
   project        = 42
   cluster_issuer = "https://oidc.example.com/id/a2p"
   END
   ```

   Leave `cluster_issuer` out for GKE.

   When [Crossplane](make-with-crossplane-on-gcp.md) makes Capacities here too, add `crossplane = true`. It is then trusted in the cluster of `cluster_issuer`. When it runs in another one, and always with GKE, give the issuer of that one as `crossplane_issuer`,
   where Google can read its keys. The cluster says which it is:

   ```bash
   kubectl get --raw /.well-known/openid-configuration | jq -r .issuer
   ```

2. Sign in, and enable the two services that the rest needs:

   ```bash
   gcloud auth application-default login
   gcloud services enable cloudresourcemanager.googleapis.com serviceusage.googleapis.com --project=example-a2p-dev
   ```

3. Read the plan, then apply it. A rule of the organisation takes up to 15 minutes to act. When Google does not know the new one yet, apply again.

   ```bash
   terraform -chdir=terraform/bootstrap/gcp init
   terraform -chdir=terraform/bootstrap/gcp apply -var-file="$PWD/gcp-dev-eu.tfvars"
   ```

4. Keep `terraform/bootstrap/gcp/terraform.tfstate` where you keep such files. It has no secret, and git ignores it. Whoever has it and your rights can change or remove all this.

| It makes | For |
|---|---|
| The pool `a2p-jobs` | The jobs of the project of requests, by the token that GitLab gives them. Its attribute `grant` is `apply` for protected `main` only |
| The pool `a2p-workloads`, not for GKE | The pods of the cluster, in the namespaces `a2p-ns-*` |
| The account `a2p-plan` | A job of any branch of the project that plans, or the daily look. It reads the settings of buckets and the states, never another object |
| The account `a2p-apply` | A job of protected `main` that applies. It makes and removes buckets, and on `a2p-os-*` it can give and take the two roles that an `access` can have, and no other |
| The pool and the account `a2p-crossplane`, only with `crossplane = true` | The provider of Crossplane in that cluster, by the one ServiceAccount it has. It can do to buckets what `a2p-apply` can, reads no state, and cannot list the buckets of the project |
| The bucket `a2p-state-<project>-<region>` | A state for each Capacity, and its lock. What is deleted there can be brought back for 90 days |
| Eight policies of the project | No bucket with another name or in another region, none that is public or has rights on single objects, no plain HTTP, no keys of service accounts, neither made nor uploaded, no HMAC keys, no Editor by default for a new default account |

What [each account may do](../../terraform/tests/bootstrap/gcp/rights.json) is a file for a review.

**What a stolen `a2p-apply` or `a2p-crossplane` could do.** Google limits which roles it gives, not to whom. So it can open the buckets of this placement to anyone it knows, and reach nothing else of the project. The policy
`iam.managed.allowedPolicyMembers` closes this. It is not set here, because it needs the list of all who have rights in the project. Until you set it, [look who has rights](#see-who-has-rights-on-the-buckets): a2p does not.

## Take off the basic roles

**Nobody, and no default account, may stay Viewer, Editor or Owner of the project.** Google gives each of them [rights on every new bucket](https://docs.cloud.google.com/storage/docs/access-control/iam-roles#basic-roles-modifiable): a Viewer reads all objects in it, and an Editor or an Owner also deletes them and gives rights to others.
No file on `main` says so, and a2p does not see it.

The policy `iam.automaticIamGrantsForDefaultServiceAccounts` of the bootstrap makes no new default account an Editor. It changes nothing for one that exists, nor for a person. See who has such a role, in the project or from a folder or the organisation above it:

```bash
gcloud projects get-ancestors-iam-policy example-a2p-dev --format=json | jq -r '
  .[] | "\(.type) \(.id)" as $at | .policy.bindings[]? |
  select(.role | IN("roles/viewer", "roles/editor", "roles/owner")) | "\($at) \(.role) \(.members[])"'
```

Take each off, where it was given, and your own at the end:

```bash
gcloud projects remove-iam-policy-binding example-a2p-dev --role=roles/editor --member=serviceAccount:210987654321-compute@developer.gserviceaccount.com
```

- One can stay: `NUMBER@cloudservices.gserviceaccount.com`, with which only Google works. The groups of machines of GKE [stop working without it](https://docs.cloud.google.com/compute/docs/access/service-accounts#google_apis_service_agent).
- Before you take Editor from the default account of Compute Engine, give the nodes of GKE [an account with fewer rights](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/hardening-your-cluster#use_least_privilege_sa).
- An administrator of the organisation can make you Owner again, to apply a change of the bootstrap. For the next section, `roles/storage.admin` and `roles/logging.viewer` are enough.

## See who has rights on the buckets

a2p and both engines look only at the grants that they made. Another one is in no phase and in no message, so look yourself: regularly, after an identity was stolen, and [after the loss of a cluster with Crossplane](make-with-crossplane-on-gcp.md#after-the-loss-of-the-cluster).

```bash
for bucket in $(gcloud storage buckets list --project=example-a2p-dev --format='value(name)' | grep '^a2p-os-'); do
  gcloud storage buckets get-iam-policy "gs://$bucket" --format=json |
    jq -r --arg bucket "$bucket" '.bindings[]? | "\($bucket) \(.condition.title // "-") \(.role) \(.members[])"'
done
```

Each line must be one of these two:

- **An `access` on `main`.** Its file, in `capacity/terraform-gcp/gcp-dev-eu/access/` or `capacity/crossplane-gcp/gcp-dev-eu/access/`, has the `uid` that is second in the line, and the same namespace and ServiceAccount. `read-only` is `roles/storage.objectViewer`, `read-write` is
  `roles/storage.objectUser`. The pool is that of the placement. Two lines with one `uid` are two roles: the one that the file does not have is too much, unless its change is being applied.
- **A role `roles/storage.legacy…` for `projectOwner:`, `projectEditor:` or `projectViewer:`**, which Google gives itself. It gives nobody anything once the basic roles are taken off.

Take off what is too much:

```bash
gcloud storage buckets remove-iam-policy-binding gs://BUCKET --role=ROLE --member=MEMBER --all
```

Google writes each change of these rights into [the audit log for the activity of administrators](https://docs.cloud.google.com/storage/docs/audit-logging), which nobody can turn off. It has the account, and who used it: the number of a job for `a2p-apply`, the ServiceAccount of the provider for `a2p-crossplane`.

```bash
gcloud logging read --project=example-a2p-dev --freshness=7d --format=json '
  logName="projects/example-a2p-dev/logs/cloudaudit.googleapis.com%2Factivity"
  resource.type="gcs_bucket" protoPayload.methodName:"setIam"' | jq -r '
  .[] | .protoPayload.authenticationInfo as $who |
  "\(.timestamp) \(.resource.labels.bucket_name) \($who.principalEmail) \($who.serviceAccountDelegationInfo[0].principalSubject? // "-")"'
```

An entry is misuse when no merge of an `access` for that bucket explains it, or its account is neither of the two. No alert of a2p says so. To get one, make an alert in Google's logging from this filter. Google's page does not say how the method is called, so compare the filter with the entry of
a first real access before you rely on it.

## Give it to the pipeline

Include the template once more, with the output `place`, [as for AWS](prepare-an-aws-account.md#give-it-to-the-pipeline):

```bash
terraform -chdir=terraform/bootstrap/gcp output -raw place
```

The image gets the provider of Google when a `place` names it.

## Offer it

In the [configuration](../reference/cli.md#offerings) of every server, with the output `audience`:

```json
"placements": [
  {"name": "gcp-dev-eu", "provider": "gcp", "account": "example-a2p-dev", "region": "europe-west1", "residency": "eu", "environment": "development",
   "terraform-gcp": {"audience": "//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster"}}
],
"offerings": [
  {"kind": "object-storage", "plan": "gcs-standard", "module": "terraform-gcp", "placements": ["gcp-dev-eu"],
   "description": "Private, encrypted, former versions stay for 30 days",
   "settings": {"root_module": 1, "expire_noncurrent_days": 30, "soft_delete_days": 30}},
  {"kind": "access", "module": "terraform-gcp", "placements": ["gcp-dev-eu"], "settings": {"root_module": 1}}
]
```

The names of the namespace and of the ServiceAccount in an `access` can have 97 characters together, because Google refuses an identity of more than 127. a2p takes a longer pair, and then no grant is made: the plan of the merge request fails with Terraform, and Argo CD
refuses the chart with Crossplane. For GKE every name that a2p takes is short enough.

Another cloud is another plan, because a program for one interface cannot use the other. a2p adds to the description that it is not for clients of S3, and how long Google keeps what was deleted. Then [open both kinds to an agent](offer-a-plan.md#open-it-to-an-agent).

## Take it away

First [release everything](offer-a-plan.md#take-it-away) in the placement, and take it out of the pipeline. Then empty the state bucket, with all versions, and:

```bash
terraform -chdir=terraform/bootstrap/gcp destroy -var-file="$PWD/gcp-dev-eu.tfvars"
```

Google keeps the names of what was deleted, so the bootstrap cannot make it again at once:

| Deleted | Can be brought back for | Its name is free after |
|---|---|---|
| A pool or a provider | 30 days | 30 days |
| A custom role | **7 days** | up to 44 days |

To prepare the same project again before that, bring each back and import it. For a role this is possible in the first week only. After that, wait, or use another project:

```bash
gcloud iam workload-identity-pools undelete a2p-jobs --location=global --project=example-a2p-dev
gcloud iam workload-identity-pools providers undelete gitlab --workload-identity-pool=a2p-jobs --location=global --project=example-a2p-dev
gcloud iam roles undelete a2p_plan --project=example-a2p-dev
```
