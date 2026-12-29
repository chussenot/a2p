# What a project of Google Cloud gives to one placement of a2p (ADR-0022): whom it trusts, what these may do, and where the
# states are. The administrator applies it, with their own rights: docs/how-to/prepare-a-gcp-project.md. No pipeline does,
# and no account below can change any of this.
# shortcut: one placement for each project. The names of buckets do not say whose they are, so a second placement in the
# same project would need conditions that tell them apart.
terraform {
  required_version = ">= 1.17.0"

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "8.12.0"
    }
  }
}

variable "account" {
  description = "The id of the project of Google Cloud. Not its number."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.account))
    error_message = "The id of a project has 6 to 30 lower-case letters, digits and hyphens."
  }
}

variable "organization" {
  description = "The number of the organisation that has the project. The rules for the names of buckets are kept there."
  type        = string
  validation {
    condition     = can(regex("^[0-9]+$", var.organization))
    error_message = "An organisation has a number."
  }
}

variable "region" {
  description = "The region of the placement. No bucket of the project can be made elsewhere."
  type        = string
  validation {
    condition     = can(regex("^[a-z]+-[a-z]+[0-9]+$", var.region))
    error_message = "This is not one region. Several, such as EU, are none."
  }
}

variable "placement" {
  description = "The name of the placement in the configuration of a2p."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9]*(-[a-z0-9]+)*$", var.placement))
    error_message = "The name is not that of a placement."
  }
}

variable "gitlab_issuer" {
  description = "The issuer of GitLab's identity tokens, as their claim iss has it."
  type        = string
  validation {
    condition     = can(regex("^https://[^*?]*[^*?/]$", var.gitlab_issuer))
    error_message = "An issuer is an https address without a slash at the end."
  }
}

variable "gitlab_keys" {
  description = "The public keys of GitLab, a document JWKS, when Google cannot read them at the issuer."
  type        = string
  default     = null
}

variable "project" {
  description = "The number in GitLab of the project of requests. Not its path, which another project could have later."
  type        = number
}

variable "cluster_issuer" {
  description = "The issuer of the tokens of ServiceAccounts, in the cluster whose workloads use what a2p makes here. Null for the clusters of GKE in this project."
  type        = string
  default     = null
  validation {
    condition     = var.cluster_issuer == null || can(regex("^https://[^*?]*[^*?/]$", var.cluster_issuer))
    error_message = "An issuer is an https address without a slash at the end."
  }
}

variable "cluster_keys" {
  description = "The public keys of that cluster, a document JWKS, when Google cannot read them at the issuer."
  type        = string
  default     = null
}

variable "crossplane" {
  description = "Whether Crossplane makes Capacities of this placement too, in the cluster with the issuer below, else with cluster_issuer."
  type        = bool
  default     = false
  validation {
    condition     = !var.crossplane || var.crossplane_issuer != null || var.cluster_issuer != null
    error_message = "Google must know the cluster where Crossplane runs: with GKE too, crossplane_issuer says which."
  }
}

variable "crossplane_issuer" {
  description = "The issuer of the tokens of ServiceAccounts in the cluster where Crossplane runs, when that is not cluster_issuer. Google reads its public keys there."
  type        = string
  default     = null
  validation {
    condition     = var.crossplane_issuer == null || can(regex("^https://[^*?]*[^*?/]$", var.crossplane_issuer))
    error_message = "An issuer is an https address without a slash at the end."
  }
}

provider "google" {
  project = var.account
  region  = var.region
  # The rules of an organisation are refused to a person whose requests name no project that pays for them.
  billing_project       = var.account
  user_project_override = true
}

locals {
  audience = { for command in ["plan", "apply"] : command => "a2p:${var.placement}:${command}" }
  # What a job may be, by its token: "apply" only on protected main, "plan" on any branch, and nothing with another token.
  grant = join(" : ", [
    "assertion.aud == '${local.audience.apply}' && assertion.sub == 'job_project_id:${var.project}:ref_type:branch:ref:main:ref_protected:true' ? 'apply'",
    "assertion.aud == '${local.audience.plan}' ? 'plan'",
    "'none'",
  ])
  pool = var.cluster_issuer == null ? join("/", [
    "projects/${data.google_project.this.number}/locations/global/workloadIdentityPools", "${var.account}.svc.id.goog",
  ]) : google_iam_workload_identity_pool.this["workloads"].name

  # Crossplane's provider, by the name that platform/gcp-provider gives it. Only it can be that ServiceAccount.
  crossplane = "system:serviceaccount:crossplane-system:provider-gcp-storage"
  accounts = merge(
    { for command in keys(local.audience) : command => "The jobs of a2p that ${command}" },
    var.crossplane ? { crossplane = "Crossplane, which makes Capacities of a2p" } : {},
  )
  # What each account may do. No object of a bucket, and no policy but that of a bucket.
  permissions = {
    # Of the whole project: these know no bucket. A list gives the names, the labels and the settings of all: a2p-terraform
    # proves an end by it, and Crossplane has no use for it.
    plan       = ["storage.buckets.list"]
    apply      = ["storage.buckets.create", "storage.buckets.list"]
    crossplane = ["storage.buckets.create"]
  }
  look    = ["storage.buckets.get", "storage.buckets.getIamPolicy"]
  change  = concat(local.look, ["storage.buckets.delete", "storage.buckets.setIamPolicy", "storage.buckets.update"])
  buckets = "resource.type == 'storage.googleapis.com/Bucket' && resource.name.startsWith('projects/_/buckets/a2p-os-')"
  # Whatever grant of a bucket is changed, only these two roles can be given or taken.
  roles = "api.getAttribute('iam.googleapis.com/modifiedGrantsByRole', []).hasOnly(['roles/storage.objectUser', 'roles/storage.objectViewer'])"
}

data "google_project" "this" {
  depends_on = [google_project_service.this]
}

resource "google_project_service" "this" {
  for_each           = toset(["cloudresourcemanager", "iam", "iamcredentials", "orgpolicy", "storage", "sts"])
  service            = "${each.key}.googleapis.com"
  disable_on_destroy = false # others in the project can need them
}

# One for each trust: what is in a pool is known by its subject alone.
resource "google_iam_workload_identity_pool" "this" {
  for_each                  = toset(concat(["jobs"], var.cluster_issuer == null ? [] : ["workloads"], var.crossplane ? ["crossplane"] : []))
  workload_identity_pool_id = "a2p-${each.key}"
  description               = { jobs = "The jobs of a2p's pipeline.", workloads = "The pods that use what a2p made.", crossplane = "Crossplane's provider." }[each.key]
  depends_on                = [google_project_service.this]
}

resource "google_iam_workload_identity_pool_provider" "gitlab" {
  workload_identity_pool_id          = google_iam_workload_identity_pool.this["jobs"].workload_identity_pool_id
  workload_identity_pool_provider_id = "gitlab"
  # The colon after the number belongs to it: without, project 4 would be project 40 too.
  attribute_condition = "assertion.sub.startsWith('job_project_id:${var.project}:') && attribute.grant != 'none'"
  attribute_mapping = {
    # Not the claim sub: it has the name of the branch, and Google takes 127 characters. This one leads to the job.
    "google.subject"  = "'job:' + string(assertion.job_id)"
    "attribute.grant" = local.grant
  }
  oidc {
    issuer_uri        = var.gitlab_issuer
    allowed_audiences = values(local.audience)
    jwks_json         = var.gitlab_keys
  }
}

resource "google_iam_workload_identity_pool_provider" "cluster" {
  count                              = var.cluster_issuer == null ? 0 : 1
  workload_identity_pool_id          = google_iam_workload_identity_pool.this["workloads"].workload_identity_pool_id
  workload_identity_pool_provider_id = "cluster"
  attribute_condition                = "assertion.sub.startsWith('system:serviceaccount:a2p-ns-')"
  attribute_mapping                  = { "google.subject" = "assertion.sub" }
  oidc {
    issuer_uri = var.cluster_issuer # without audiences, a token must be for this very provider
    jwks_json  = var.cluster_keys
  }
}

# The token is not for this very provider, as that of a workload is: one token does for the projects of all placements.
resource "google_iam_workload_identity_pool_provider" "crossplane" {
  count                              = var.crossplane ? 1 : 0
  workload_identity_pool_id          = google_iam_workload_identity_pool.this["crossplane"].workload_identity_pool_id
  workload_identity_pool_provider_id = "cluster"
  attribute_condition                = "assertion.sub == '${local.crossplane}'"
  attribute_mapping                  = { "google.subject" = "assertion.sub" }
  oidc {
    issuer_uri        = coalesce(var.crossplane_issuer, var.cluster_issuer)
    allowed_audiences = ["a2p-crossplane"]
    jwks_json         = var.crossplane_issuer == null ? var.cluster_keys : null
  }
}

resource "google_service_account" "this" {
  for_each     = local.accounts
  account_id   = "a2p-${each.key}"
  display_name = each.value
  depends_on   = [google_project_service.this]
}

resource "google_service_account_iam_member" "crossplane" {
  count              = var.crossplane ? 1 : 0
  service_account_id = google_service_account.this["crossplane"].name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principal://iam.googleapis.com/${google_iam_workload_identity_pool.this["crossplane"].name}/subject/${local.crossplane}"
}

resource "google_service_account_iam_member" "job" {
  for_each           = local.audience
  service_account_id = google_service_account.this[each.key].name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principalSet://iam.googleapis.com/${google_iam_workload_identity_pool.this["jobs"].name}/attribute.grant/${each.key}"
}

resource "google_project_iam_custom_role" "project" {
  for_each    = local.accounts
  role_id     = "a2p_${each.key}"
  title       = "a2p ${each.key}"
  description = "${each.value}: in the project."
  permissions = local.permissions[each.key]
  depends_on  = [google_project_service.this]
}

resource "google_project_iam_custom_role" "buckets" {
  for_each    = local.accounts
  role_id     = "a2p_${each.key}_buckets"
  title       = "a2p ${each.key}, buckets"
  description = "${each.value}: the buckets that a2p made."
  permissions = each.key == "plan" ? local.look : local.change
  depends_on  = [google_project_service.this]
}

resource "google_project_iam_member" "project" {
  for_each = google_service_account.this
  project  = var.account
  role     = google_project_iam_custom_role.project[each.key].name
  member   = each.value.member
}

resource "google_project_iam_member" "buckets" {
  for_each = google_service_account.this
  project  = var.account
  role     = google_project_iam_custom_role.buckets[each.key].name
  member   = each.value.member
  condition {
    title       = "Only buckets of a2p"
    description = "Two roles can be given on them, to use their objects."
    expression  = each.key == "plan" ? local.buckets : "${local.buckets} && ${local.roles}"
  }
}

resource "google_storage_bucket" "state" {
  name                        = "a2p-state-${var.account}-${var.region}"
  location                    = upper(var.region)
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  versioning {
    enabled = true
  }
  # Who may write a state may delete its former versions too. This is what brings them back.
  soft_delete_policy {
    retention_duration_seconds = 90 * 86400
  }
  # Each job leaves a former version of a state and of a lock.
  lifecycle_rule {
    action {
      type = "Delete"
    }
    condition {
      days_since_noncurrent_time = 90
      with_state                 = "ARCHIVED"
    }
  }
  depends_on = [google_project_service.this]
}

resource "google_storage_bucket_iam_member" "state" {
  for_each = { plan = "roles/storage.objectViewer", apply = "roles/storage.objectUser" }
  bucket   = google_storage_bucket.state.name
  role     = each.value
  member   = google_service_account.this[each.key].member
}

# A right to make buckets knows no name, so this is what refuses another name or another region, to everyone in the project.
resource "google_org_policy_custom_constraint" "buckets" {
  parent         = "organizations/${var.organization}"
  name           = "custom.a2pBuckets${substr(sha1(var.account), 0, 12)}" # letters and digits only, once in the organisation
  display_name   = "Buckets of a2p in ${var.account}"
  description    = "A bucket of this project is one of a2p, in ${var.region}: its name begins with a2p-os- or a2p-state-."
  resource_types = ["storage.googleapis.com/Bucket"]
  method_types   = ["CREATE"]
  action_type    = "ALLOW"
  condition      = "resource.name.matches('^a2p-(os|state)-') && resource.location == '${upper(var.region)}'"
  depends_on     = [google_project_service.this]
}

resource "google_org_policy_policy" "enforced" {
  for_each = toset([
    google_org_policy_custom_constraint.buckets.name,
    "iam.automaticIamGrantsForDefaultServiceAccounts", # a default account would be Editor, and so have rights on each bucket
    "iam.disableServiceAccountKeyCreation",
    "iam.disableServiceAccountKeyUpload",
    "storage.publicAccessPrevention",
    "storage.secureHttpTransport", # Cloud Storage answers plain HTTP without it
    "storage.uniformBucketLevelAccess",
  ])
  parent = "projects/${var.account}"
  name   = "projects/${var.account}/policies/${each.key}"
  spec {
    rules {
      enforce = "TRUE"
    }
  }
  depends_on = [google_project_service.this]
}

# A key of the kind that S3 has would be a secret that does not end.
resource "google_org_policy_policy" "signed" {
  parent = "projects/${var.account}"
  name   = "projects/${var.account}/policies/storage.restrictAuthTypes"
  spec {
    rules {
      values {
        denied_values = ["in:ALL_HMAC_SIGNED_REQUESTS"]
      }
    }
  }
  depends_on = [google_project_service.this]
}

output "place" {
  description = "The input `place` of templates/a2p-terraform.yml."
  value = jsonencode({
    provider   = "gcp"
    account    = var.account
    region     = var.region
    roles      = { for command in keys(local.audience) : command => google_service_account.this[command].email }
    federation = "//iam.googleapis.com/${google_iam_workload_identity_pool_provider.gitlab.name}"
    workloads  = { pool = local.pool }
    terraform = {
      backend  = { gcs = { bucket = google_storage_bucket.state.name, prefix = "capacity/{uid}" } }
      provider = { google = { project = var.account, region = var.region } }
    }
  })
}

output "audience" {
  description = "The member `terraform-gcp.audience` of the placement, in the configuration of a2p."
  value       = var.cluster_issuer == null ? "${var.account}.svc.id.goog" : "//iam.googleapis.com/${google_iam_workload_identity_pool_provider.cluster[0].name}"
}

output "crossplane" {
  description = "How the token of Crossplane's provider becomes a2p-crossplane: what scripts/placement.sh writes into platform/gcp-provider/places.yaml. No secret."
  value = var.crossplane ? jsonencode({
    type                              = "external_account"
    audience                          = "//iam.googleapis.com/${google_iam_workload_identity_pool_provider.crossplane[0].name}"
    subject_token_type                = "urn:ietf:params:oauth:token-type:jwt"
    token_url                         = "https://sts.googleapis.com/v1/token"
    service_account_impersonation_url = "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/${google_service_account.this["crossplane"].email}:generateAccessToken"
    credential_source                 = { file = "/var/run/a2p/gcp/token" }
  }) : null
}
