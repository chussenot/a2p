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
- **Your rights**: Owner of the project, and Organization Policy Administrator (`roles/orgpolicy.policyAdmin`) of the organisation, where Google keeps the rule for names. An Owner alone cannot apply this.
- **GitLab says which project asks**, by its number: the same settings as [for AWS](prepare-an-aws-account.md#before-you-begin). `main` of that project is protected, and no other branch is called so.
- **Google knows the public keys** of GitLab and of the cluster with the workloads. It reads them at the issuer. When it cannot reach one, upload them, and again whenever a key changes:

  ```bash
  export TF_VAR_gitlab_keys="$(curl -fsS https://gitlab.example.com/oauth/discovery/keys)"
  export TF_VAR_cluster_keys="$(kubectl get --raw /openid/v1/jwks)"
  ```

  For clusters of GKE in this project there is nothing to do.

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
| Six policies of the project | No bucket with another name or in another region, none that is public or has rights on single objects, no plain HTTP, no keys of service accounts, no HMAC keys |

What [each account may do](../../terraform/tests/bootstrap/gcp/rights.json) is a file for a review.

**What a stolen `a2p-apply` or `a2p-crossplane` could do.** Google limits which roles it gives, not to whom. So it can open the buckets of this placement to anyone it knows, and reach nothing else of the project. The policy
`iam.managed.allowedPolicyMembers` closes this. It is not set here, because it needs the list of all who have rights in the project.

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

Another cloud is another plan, because a program for one interface cannot use the other. a2p adds to the description that it is not for clients of S3, and how long Google keeps what was deleted. Then [open both kinds to an agent](offer-a-plan.md#open-it-to-an-agent).

## Take it away

First [release everything](offer-a-plan.md#take-it-away) in the placement, and take it out of the pipeline. Then empty the state bucket, with all versions, and:

```bash
terraform -chdir=terraform/bootstrap/gcp destroy -var-file="$PWD/gcp-dev-eu.tfvars"
```

Google keeps the names of a deleted pool and of a deleted role for about a month. To prepare the same project again before that, bring them back and import them:

```bash
gcloud iam workload-identity-pools undelete a2p-jobs --location=global --project=example-a2p-dev
gcloud iam roles undelete a2p_plan --project=example-a2p-dev
```
