# What an account of AWS gives to one placement of a2p (ADR-0022): whom it trusts, what these may do, and where the states
# are. The administrator of the account applies it, with their own rights: docs/how-to/prepare-an-aws-account.md. No
# pipeline does, and neither role below can change any of this.
# shortcut: one placement for each account. The names of buckets do not say whose they are, so a second placement in the
# same account would need policies that tell them apart.
terraform {
  required_version = ">= 1.17.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "account" {
  description = "The number of the account. Nothing is done in another one."
  type        = string
  validation {
    condition     = can(regex("^[0-9]{12}$", var.account))
    error_message = "An account has 12 digits."
  }
}

variable "region" {
  description = "The region of the placement."
  type        = string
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
  description = "The issuer of GitLab's identity tokens, as their claim iss has it. AWS reads its documents there."
  type        = string
  validation {
    condition     = can(regex("^https://[^*?]*[^*?/]$", var.gitlab_issuer))
    error_message = "An issuer is an https address without a slash at the end."
  }
}

variable "project" {
  description = "The number in GitLab of the project of requests. Not its path, which another project could have later."
  type        = number
}

variable "cluster_issuer" {
  description = "The issuer of the tokens of ServiceAccounts, in the cluster whose workloads use what a2p makes here."
  type        = string
  validation {
    condition     = can(regex("^https://[^*?]*[^*?/]$", var.cluster_issuer))
    error_message = "An issuer is an https address without a slash at the end."
  }
}

variable "crossplane" {
  description = "Whether Crossplane makes Capacities of this placement too, in the cluster with that issuer."
  type        = bool
  default     = false
}

provider "aws" {
  region              = var.region
  allowed_account_ids = [var.account]
}

locals {
  gitlab    = trimprefix(var.gitlab_issuer, "https://")
  cluster   = trimprefix(var.cluster_issuer, "https://")
  audience  = { for command in ["plan", "apply"] : command => "a2p:${var.placement}:${command}" }
  boundary  = "arn:aws:iam::${var.account}:policy/a2p-boundary"
  buckets   = "arn:aws:s3:::a2p-os-*"
  roles     = "arn:aws:iam::${var.account}:role/a2p/${var.placement}/*"
  states    = "arn:aws:s3:::${aws_s3_bucket.state.bucket}"
  this      = { StringEquals = { "aws:ResourceAccount" = var.account } } # a bucket with such a name can be anybody's
  protected = "job_project_id:${var.project}:ref_type:branch:ref:main:ref_protected:true"

  # The configuration of what a2p makes, and the states. No object, and none of the policies' effects.
  look = [
    {
      Effect = "Allow"
      Action = [
        "s3:ListBucket", # also what tells whether a bucket is there
        "s3:GetAccelerateConfiguration", "s3:GetBucketAcl", "s3:GetBucketCORS", "s3:GetBucketLocation", "s3:GetBucketLogging", "s3:GetBucketObjectLockConfiguration",
        "s3:GetBucketOwnershipControls", "s3:GetBucketPolicy", "s3:GetBucketPublicAccessBlock", "s3:GetBucketRequestPayment", "s3:GetBucketTagging",
        "s3:GetBucketVersioning", "s3:GetBucketWebsite", "s3:GetEncryptionConfiguration", "s3:GetLifecycleConfiguration", "s3:GetReplicationConfiguration",
        "s3:ListTagsForResource",
      ]
      Resource  = local.buckets
      Condition = local.this
    },
    {
      Effect   = "Allow"
      Action   = ["iam:GetRole", "iam:GetRolePolicy", "iam:ListAttachedRolePolicies", "iam:ListInstanceProfilesForRole", "iam:ListRolePolicies"]
      Resource = local.roles
    },
    # These know no resource. They give names and tags of the whole account.
    { Effect = "Allow", Action = ["iam:ListRoles", "s3:ListAllMyBuckets", "tag:GetResources"], Resource = "*" },
    { Effect = "Allow", Action = "s3:ListBucket", Resource = local.states, Condition = local.this },
    { Effect = "Allow", Action = "s3:GetObject", Resource = "${local.states}/capacity/*", Condition = local.this },
  ]
  change = [
    # In this account, because a bucket is made nowhere else. The key for that is not known for one that does not exist.
    { Effect = "Allow", Action = "s3:CreateBucket", Resource = local.buckets, Condition = { StringEquals = { "aws:RequestedRegion" = var.region } } },
    # No policy of a bucket, no list of rights on it, and none of its objects.
    {
      Effect = "Allow"
      Action = [
        "s3:DeleteBucket", "s3:PutBucketOwnershipControls", "s3:PutBucketPublicAccessBlock", "s3:PutBucketTagging", "s3:PutBucketVersioning",
        "s3:PutEncryptionConfiguration", "s3:PutLifecycleConfiguration", "s3:TagResource", "s3:UntagResource",
      ]
      Resource  = local.buckets
      Condition = local.this
    },
    # What gives a right, only where the boundary holds.
    {
      Effect    = "Allow"
      Action    = ["iam:CreateRole", "iam:PutRolePermissionsBoundary", "iam:PutRolePolicy"]
      Resource  = local.roles
      Condition = { StringEquals = { "iam:PermissionsBoundary" = local.boundary } }
    },
    {
      Effect = "Allow"
      Action = [
        "iam:DeleteRole", "iam:DeleteRolePolicy", "iam:DetachRolePolicy", "iam:TagRole", "iam:UntagRole", "iam:UpdateAssumeRolePolicy", "iam:UpdateRole",
      ]
      Resource = local.roles
    },
    { Effect = "Allow", Action = "s3:PutObject", Resource = "${local.states}/capacity/*", Condition = local.this },
    { Effect = "Allow", Action = "s3:DeleteObject", Resource = "${local.states}/capacity/*.tflock", Condition = local.this },
  ]
}

resource "aws_iam_openid_connect_provider" "gitlab" {
  url            = var.gitlab_issuer
  client_id_list = values(local.audience)
}

resource "aws_iam_openid_connect_provider" "cluster" {
  url            = var.cluster_issuer
  client_id_list = ["sts.amazonaws.com"]
}

resource "aws_s3_bucket" "state" {
  bucket = "a2p-state-${var.account}-${var.region}"
}

resource "aws_s3_bucket_public_access_block" "state" {
  bucket                  = aws_s3_bucket.state.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_versioning" "state" {
  bucket = aws_s3_bucket.state.id
  versioning_configuration {
    status = "Enabled"
  }
}

# Each job leaves a former version of a state and of a lock.
resource "aws_s3_bucket_lifecycle_configuration" "state" {
  bucket = aws_s3_bucket_versioning.state.bucket
  rule {
    id     = "former"
    status = "Enabled"
    filter {}
    noncurrent_version_expiration {
      noncurrent_days = 90
    }
    expiration {
      expired_object_delete_marker = true
    }
  }
}

# The most that a role made by a2p can do, whatever its own policy says.
resource "aws_iam_policy" "boundary" {
  name = "a2p-boundary"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Action = [
        "s3:AbortMultipartUpload", "s3:DeleteObject", "s3:GetBucketLocation", "s3:GetObject", "s3:GetObjectVersion", "s3:ListBucket", "s3:ListMultipartUploadParts",
        "s3:PutObject",
      ]
      Resource  = [local.buckets, "${local.buckets}/*"]
      Condition = local.this
    }]
  })
}

resource "aws_iam_role" "job" {
  for_each = {
    # A job of any branch. The colon after the number belongs to it: without, project 4 would be project 40 too.
    plan  = { StringEquals = { "${local.gitlab}:aud" = local.audience.plan }, StringLike = { "${local.gitlab}:sub" = "job_project_id:${var.project}:*" } }
    apply = { StringEquals = { "${local.gitlab}:aud" = local.audience.apply, "${local.gitlab}:sub" = local.protected } }
  }
  name                 = "a2p-${each.key}"
  max_session_duration = 3600
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = aws_iam_openid_connect_provider.gitlab.arn }
      Condition = each.value
    }]
  })
}

resource "aws_iam_role_policy" "job" {
  for_each = { plan = local.look, apply = concat(local.look, local.change) }
  name     = "a2p"
  role     = aws_iam_role.job[each.key].name
  policy   = jsonencode({ Version = "2012-10-17", Statement = each.value })
}

# Only the providers of Crossplane get a token of this ServiceAccount (platform/placement-aws). They have no use for a
# state, nor for the names of the whole account, by which a2p-terraform proves an end.
resource "aws_iam_role" "crossplane" {
  count                = var.crossplane ? 1 : 0
  name                 = "a2p-crossplane"
  max_session_duration = 3600
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = aws_iam_openid_connect_provider.cluster.arn }
      Condition = { StringEquals = {
        "${local.cluster}:aud" = "sts.amazonaws.com"
        "${local.cluster}:sub" = "system:serviceaccount:a2p-place-${var.placement}:a2p-crossplane"
      } }
    }]
  })
}

resource "aws_iam_role_policy" "crossplane" {
  count = var.crossplane ? 1 : 0
  name  = "a2p"
  role  = aws_iam_role.crossplane[0].name
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [for statement in concat(local.look, local.change) : statement if contains([local.buckets, local.roles], statement.Resource)]
  })
}

output "place" {
  description = "The input `place` of templates/a2p-terraform.yml."
  value = jsonencode({
    provider  = "aws"
    account   = var.account
    region    = var.region
    roles     = { for command, role in aws_iam_role.job : command => role.arn }
    workloads = { issuer = var.cluster_issuer }
    terraform = {
      backend  = { s3 = { bucket = aws_s3_bucket.state.bucket, key = "capacity/{uid}.tfstate", region = var.region, use_lockfile = true } }
      provider = { aws = { region = var.region } }
    }
  })
}
