# Which resources of the module exist, by their names, and whose they are. Listed, because reading one that does not
# exist is an error, and an error must not look like absence.
terraform {
  required_version = ">= 1.17.0" # the image says which: a later one must still run this file

  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "3.6.0"
    }
  }
}

variable "capacity" {
  description = "The Capacity, from its file on main."
  type        = object({ resource_name = string })
}

locals {
  name = var.capacity.resource_name
  named = {
    "kubernetes_namespace_v1.this"      = { kind = "Namespace", namespace = null, name = local.name, id = local.name }
    "kubernetes_resource_quota_v1.this" = { kind = "ResourceQuota", namespace = local.name, name = "capacity", id = "${local.name}/capacity" }
    "kubernetes_limit_range_v1.this"    = { kind = "LimitRange", namespace = local.name, name = "defaults", id = "${local.name}/defaults" }
  }
}

data "kubernetes_resources" "named" {
  for_each       = local.named
  api_version    = "v1"
  kind           = each.value.kind
  namespace      = each.value.namespace
  field_selector = "metadata.name=${each.value.name}"
}

output "account" {
  description = "Where the identity of the job is, for a cloud."
  value       = null
}

output "found" {
  description = "What exists, by its address in the module."
  value = {
    for address, one in data.kubernetes_resources.named : address => {
      id    = local.named[address].id
      uid   = try(one.objects[0].metadata.annotations["a2p.chussenot.github.io/uid"], null)
      owner = try(one.objects[0].metadata.annotations["a2p.chussenot.github.io/owner"], null)
    } if length(one.objects) > 0
  }
}
