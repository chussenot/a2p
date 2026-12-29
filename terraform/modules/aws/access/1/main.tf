# A role that the pods of one ServiceAccount take to use one bucket: one Capacity, with a state of its own (ADR-0020,
# ADR-0022). a2p-terraform runs it. A version that a file on main names never changes: an improvement is the next directory.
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
  type = object({
    uid           = string
    owner         = string
    kind          = string
    name          = string
    resource_name = string
    placement     = string
    account       = string
    service_uid   = string
    parameters = object({
      service         = string
      namespace       = string
      service_account = string
      role            = string
    })
    # The issuer of the tokens of the cluster. It comes from the pipeline, because no request may choose who is trusted.
    workloads = object({ issuer = string })
  })
}

locals {
  name   = "${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}"
  issuer = trimprefix(var.capacity.workloads.issuer, "https://")
  # As terraform/modules/aws/object-storage names it, for the Capacity with this id: a later one of the same name has another.
  bucket = "arn:aws:s3:::a2p-os-${split(".", var.capacity.parameters.service)[1]}-${substr(var.capacity.service_uid, 4, 12)}"

  read  = ["s3:GetObject", "s3:GetObjectVersion"]
  write = ["s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"]
  # Never without TLS, and never a bucket of this name in another account.
  only = {
    Bool         = { "aws:SecureTransport" = "true" }
    StringEquals = { "aws:ResourceAccount" = var.capacity.account }
  }
}

resource "aws_iam_role" "this" {
  name                  = local.name
  path                  = "/a2p/${var.capacity.placement}/"
  permissions_boundary  = "arn:aws:iam::${var.capacity.account}:policy/a2p-boundary"
  max_session_duration  = 3600
  force_detach_policies = true # one that somebody attached by hand does not keep the role
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = "arn:aws:iam::${var.capacity.account}:oidc-provider/${local.issuer}" }
      Condition = {
        StringEquals = {
          "${local.issuer}:aud" = "sts.amazonaws.com"
          "${local.issuer}:sub" = "system:serviceaccount:a2p-ns-${var.capacity.parameters.namespace}:${var.capacity.parameters.service_account}"
        }
      }
    }]
  })
  # `find` knows by the first two whose a role is.
  tags = {
    "a2p:uid"       = var.capacity.uid
    "a2p:owner"     = var.capacity.owner
    "a2p:capacity"  = "${var.capacity.kind}.${var.capacity.name}"
    "a2p:placement" = var.capacity.placement
    "managed-by"    = "terraform"
  }
}

resource "aws_iam_role_policy" "this" {
  name = "a2p"
  role = aws_iam_role.this.name
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Effect = "Allow", Action = ["s3:ListBucket", "s3:GetBucketLocation"], Resource = local.bucket, Condition = local.only },
      {
        Effect    = "Allow"
        Action    = var.capacity.parameters.role == "read-write" ? concat(local.read, local.write) : local.read
        Resource  = "${local.bucket}/*"
        Condition = local.only
      },
    ]
  })
}

# Whatever else the role was given by hand is seen, and taken from it by the next execution.
resource "aws_iam_role_policies_exclusive" "this" {
  role_name    = aws_iam_role.this.name
  policy_names = [aws_iam_role_policy.this.name]
}

resource "aws_iam_role_policy_attachments_exclusive" "this" {
  role_name   = aws_iam_role.this.name
  policy_arns = []
}

output "health" {
  description = "What exists and does not work, by its address: pending or broken."
  value       = {}
}
