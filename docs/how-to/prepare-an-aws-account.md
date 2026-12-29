---
title: Prepare an AWS account
description: Give a2p's pipeline a place in an account of AWS, without a key, and offer object storage and access there.
audience: maintainers
---

# Prepare an AWS account

**Unproven.** No account of AWS has seen what is on this page. It was checked with a stand-in for AWS, which does not look at the conditions of a policy.

This is for the administrator of the account. It is done once, with your own rights, on your machine. No pipeline does it, and what it gives to a2p's jobs does not let them change it. a2p itself gets nothing in the account
([why](../explanation/decisions/0022-cloud-identities.md)).

## Before you begin

- **An account for this placement alone.** What a job may do there reaches every bucket called `a2p-os-*` of the account, so a second placement needs a second account. The names of all its buckets and
  roles can be read by the jobs too.
- **GitLab says which project asks.** By default its tokens name the path of a project, which another project could get later. For the project of requests, numbered `PROJECT` here, the subject must be made of its number.
  `scripts/gitlab.sh project` sets this on the local platform; elsewhere:

  ```bash
  curl --request PUT --header "PRIVATE-TOKEN: $(cat token)" "https://gitlab.example.com/api/v4/projects/PROJECT" \
    --data 'ci_id_token_sub_claim_components[]=job_project_id' --data 'ci_id_token_sub_claim_components[]=ref_type' \
    --data 'ci_id_token_sub_claim_components[]=ref' --data 'ci_id_token_sub_claim_components[]=ref_protected'
  ```

- **`main` of that project is protected**, and no other branch is called so. The role that applies trusts it.
- **AWS can read both issuers**, that of GitLab and that of the cluster with the workloads. From the internet, `<issuer>/.well-known/openid-configuration` and the address that it has in `jwks_uri` must answer.

  ```bash
  kubectl get --raw /.well-known/openid-configuration | jq -r .issuer
  ```

  When they cannot be reached, publish both documents under an address that can, and make it the issuer: `ci_id_tokens_issuer_url` in `gitlab.rb`, `--service-account-issuer` of the cluster's API server. They hold
  public keys only. Publish them again whenever a key changes.

## Apply the bootstrap

1. Write what it needs into a file, which has no secret:

   ```bash
   cat >aws-dev-eu.tfvars <<'END'
   account        = "111122223333"
   region         = "eu-west-1"
   placement      = "aws-dev-eu"
   gitlab_issuer  = "https://gitlab.example.com"
   project        = 42
   cluster_issuer = "https://oidc.example.com/id/a2p"
   END
   ```

2. Read the plan, then apply it, signed in as an administrator of that account. In another account it refuses to begin.

   ```bash
   terraform -chdir=terraform/bootstrap/aws init
   terraform -chdir=terraform/bootstrap/aws apply -var-file="$PWD/aws-dev-eu.tfvars"
   ```

3. Keep `terraform/bootstrap/aws/terraform.tfstate` where you keep such files. It has no secret, and git ignores it. Whoever has it and your rights can change or remove all this.

| It makes | For |
|---|---|
| Two OpenID Connect providers | GitLab and the cluster, whose tokens the account accepts from now on |
| The role `a2p-plan` | A job of any branch of the project that plans, or the daily look. It reads settings and states, and the names of objects, never an object |
| The role `a2p-apply` | A job of protected `main` that applies. It makes and removes buckets `a2p-os-*` and the roles of this placement, and can open none of them by a policy of the bucket |
| The role `a2p-crossplane`, only with `crossplane = true` in the file | The providers of [Crossplane](make-with-crossplane-on-aws.md) in the cluster with that issuer. It may do to buckets and roles what `a2p-apply` may, and reads no state |
| The policy `a2p-boundary` | The most that a role made by a2p can do: use the objects of those buckets |
| The bucket `a2p-state-<account>-<region>` | A state for each Capacity, and its lock |

What [each role may do](../../terraform/tests/bootstrap/aws/apply.json) is a file for a review.

**What a stolen `a2p-apply` could do.** It writes who is trusted by the roles that it makes, and AWS has no condition against that. So it reaches the data of every bucket of this placement, and nothing else of the account. In an
organisation, a resource control policy that refuses principals from outside closes this.

## Give it to the pipeline

In the project with the pipeline's files, include the template once more, with the output `place` as it is:

```bash
terraform -chdir=terraform/bootstrap/aws output -raw place
```

```yaml
  - local: /templates/a2p-terraform.yml
    inputs:
      placement: aws-dev-eu
      place: '<the output>'
      image: a2p/a2p-terraform:unbuilt
      plan_tags: [aws-dev-eu-plan]
      apply_tags: [aws-dev-eu-apply]
```

- The runner with the `apply` tag takes jobs of protected branches only. Neither runner needs rights of its own in AWS: a job shows its token there.
- The image gets the provider of AWS when a `place` names it. It is then about 800 MB larger.
- The schedule of the project looks at everything once a day. What a2p says about a bucket is as old as the last job, and becomes `unknown` after `evidence_max_age`.

## Offer it

In the [configuration](../reference/cli.md#offerings) of every server:

```json
"placements": [
  {"name": "aws-dev-eu", "provider": "aws", "account": "111122223333", "region": "eu-west-1", "residency": "eu", "environment": "development"}
],
"offerings": [
  {"kind": "object-storage", "plan": "standard", "module": "terraform-aws", "placements": ["aws-dev-eu"],
   "description": "Private, encrypted, former versions stay for 30 days", "settings": {"root_module": 1, "expire_noncurrent_days": 30}},
  {"kind": "access", "module": "terraform-aws", "placements": ["aws-dev-eu"], "settings": {"root_module": 1}}
]
```

Then [open both kinds to an agent](offer-a-plan.md#open-it-to-an-agent).

## Take it away

First [release everything](offer-a-plan.md#take-it-away) in the placement, and take it out of the pipeline. Then [empty the state bucket](empty-a-bucket.md#empty-it-on-aws), with all versions, and:

```bash
terraform -chdir=terraform/bootstrap/aws destroy -var-file="$PWD/aws-dev-eu.tfvars"
```
