# Which resources of the module exist, by their names, and whose they are. Listed, because reading one that does not
# exist is an error, and an error must not look like absence. Another account can have the name: that bucket is not listed.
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
  type        = object({ uid = string, resource_name = string, region = string })
}

locals {
  name = "${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}"
}

data "aws_s3_buckets" "named" {
  prefix = local.name
}

data "aws_resourcegroupstaggingapi_resources" "named" {
  for_each          = toset([for one in coalesce(data.aws_s3_buckets.named.buckets, []) : one.name if one.name == local.name])
  resource_arn_list = ["arn:aws:s3:::${each.key}"]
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
  description = "What exists, by its address in the module. The settings of the bucket are not there: making them again changes nothing."
  value = {
    for name, one in data.aws_resourcegroupstaggingapi_resources.named : "aws_s3_bucket.this" => {
      id    = name
      uid   = try(one.resource_tag_mapping_list[0].tags["a2p:uid"], null)
      owner = try(one.resource_tag_mapping_list[0].tags["a2p:owner"], null)
    }
  }
}
