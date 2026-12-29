# Which resources of the module exist, by their names, and whose they are. Listed, because reading one that does not
# exist is an error, and an error must not look like absence.
terraform {
  required_version = ">= 1.17.0" # the image says which: a later one must still run this file

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "capacity" {
  description = "The Capacity, from its file on main, and its placement."
  type        = object({ uid = string, resource_name = string, placement = string, region = string })
}

data "aws_iam_roles" "named" {
  path_prefix = "/a2p/${var.capacity.placement}/"
  name_regex  = "^${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}$"
}

data "aws_iam_role" "named" {
  for_each = data.aws_iam_roles.named.names
  name     = each.key
}

data "aws_caller_identity" "job" {}

data "aws_region" "job" {}

output "account" {
  description = "Where the identity of the job is, for a cloud."
  value       = data.aws_caller_identity.job.account_id

  precondition {
    condition     = data.aws_region.job.region == var.capacity.region
    error_message = "The provider is in another region than the placement."
  }
}

output "found" {
  description = "What exists, by its address in the module. The policy of the role is not there: making it again changes nothing."
  value = {
    for name, one in data.aws_iam_role.named : "aws_iam_role.this" => {
      id    = name
      uid   = lookup(one.tags, "a2p:uid", null)
      owner = lookup(one.tags, "a2p:owner", null)
    }
  }
}
