# A bucket for one Capacity, which has a state of its own (ADR-0020). a2p-terraform runs it.
# A version that a file on main names never changes: an improvement is the next directory.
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
    settings = object({
      expire_noncurrent_days = number
    })
  })
}

resource "aws_s3_bucket" "this" {
  # With a part of the id: a later Capacity of the same name does not meet what this one left.
  bucket = "${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}"
  # Without force_destroy, so S3 refuses to delete a bucket that has an object, a former version or a delete marker.
  # `find` knows by the first two whose a bucket is.
  tags = {
    "a2p:uid"       = var.capacity.uid
    "a2p:owner"     = var.capacity.owner
    "a2p:capacity"  = "${var.capacity.kind}.${var.capacity.name}"
    "a2p:placement" = var.capacity.placement
    "managed-by"    = "terraform"
  }
}

# The rest are settings of the bucket. root.json has them all in `forget`: they stay while it waits to be empty.
resource "aws_s3_bucket_ownership_controls" "this" {
  bucket = aws_s3_bucket.this.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_public_access_block" "this" {
  bucket                  = aws_s3_bucket.this.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "this" {
  bucket = aws_s3_bucket.this.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_versioning" "this" {
  bucket = aws_s3_bucket.this.id
  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "this" {
  bucket = aws_s3_bucket_versioning.this.bucket # former versions exist only then
  rule {
    id     = "a2p"
    status = "Enabled"
    filter {}
    noncurrent_version_expiration {
      noncurrent_days = var.capacity.settings.expire_noncurrent_days
    }
    expiration {
      expired_object_delete_marker = true
    }
    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }
}

output "health" {
  description = "What exists and does not work, by its address: pending or broken."
  value       = {}
}
