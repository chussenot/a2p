# Which resources of the module exist, and whose they are. A policy can be read only of a bucket that exists, so the buckets
# are listed first: an error must not look like absence.
terraform {
  required_version = ">= 1.17.0" # the image says which: a later one must still run this file

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "8.12.0"
    }
  }
}

variable "capacity" {
  description = "The Capacity, from its file on main, and its placement."
  type = object({
    uid         = string
    account     = string
    service_uid = string
    parameters  = object({ service = string, role = string })
  })
}

locals {
  bucket = "a2p-os-${split(".", var.capacity.parameters.service)[1]}-${substr(var.capacity.service_uid, 4, 12)}"
  role   = var.capacity.parameters.role == "read-write" ? "roles/storage.objectUser" : "roles/storage.objectViewer"
  grants = flatten([
    for bucket, policy in data.google_storage_bucket_iam_policy.service : [
      for binding in try(jsondecode(policy.policy_data).bindings, []) : [
        for member in binding.members : { id = "b/${bucket} ${binding.role} ${member} ${var.capacity.uid}", role = binding.role, owner = try(binding.condition.description, null) }
      ] if try(binding.condition.title, "") == var.capacity.uid
    ]
  ])
}

data "google_storage_buckets" "service" {
  project = var.capacity.account
  prefix  = local.bucket
}

data "google_storage_bucket_iam_policy" "service" {
  for_each = toset([for one in coalesce(data.google_storage_buckets.service.buckets, []) : one.name if one.name == local.bucket])
  bucket   = each.key
}

output "account" {
  description = "The project that was asked. An identity without rights there gets an error, not an empty list."
  value       = data.google_storage_buckets.service.project
}

output "found" {
  description = "What exists, by its address in the module: the grant that has the id of this Capacity."
  value = {
    # Of two, after a change of the role that was stopped, the one with the former role: then the change replaces it.
    for i, one in concat([for one in local.grants : one if one.role != local.role], local.grants) :
    "google_storage_bucket_iam_member.this" => { id = one.id, uid = var.capacity.uid, owner = one.owner } if i == 0
  }
}
