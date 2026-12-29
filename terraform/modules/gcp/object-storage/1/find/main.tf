# Which resources of the module exist, by their names, and whose they are. Listed, because reading one that does not
# exist is an error, and an error must not look like absence. Another project can have the name: that bucket is not listed.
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
  type        = object({ uid = string, resource_name = string, account = string })
}

locals {
  name = "${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}"
}

data "google_storage_buckets" "named" {
  project = var.capacity.account
  prefix  = local.name
}

output "account" {
  description = "The project that was asked. An identity without rights there gets an error, not an empty list."
  value       = data.google_storage_buckets.named.project
}

output "found" {
  description = "What exists, by its address in the module."
  value = {
    for one in coalesce(data.google_storage_buckets.named.buckets, []) : "google_storage_bucket.this" => {
      id    = "${var.capacity.account}/${one.name}"
      uid   = lookup(one.labels, "a2p-uid", null)
      owner = lookup(one.labels, "a2p-owner", null)
    } if one.name == local.name
  }
}
