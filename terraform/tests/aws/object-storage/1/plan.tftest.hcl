# What the module declares, with a provider that asks nobody. It says nothing of what AWS makes of it.
mock_provider "aws" {}

variables {
  capacity = {
    uid           = "cap-3f9a1c20b7e400000000000000000000"
    owner         = "agt-0123456789abcdef0123456789abcdef"
    kind          = "object-storage"
    name          = "stems"
    resource_name = "a2p-os-stems"
    placement     = "aws-dev-eu"
    settings      = { expire_noncurrent_days = 30 }
  }
}

run "plan" {
  command = plan
  assert {
    condition     = aws_s3_bucket.this.bucket == "a2p-os-stems-3f9a1c20b7e4" && aws_s3_bucket.this.force_destroy != true
    error_message = "wrong name, or a bucket that ends with its objects"
  }
  assert {
    condition = aws_s3_bucket.this.tags == tomap({
      "a2p:uid"       = "cap-3f9a1c20b7e400000000000000000000"
      "a2p:owner"     = "agt-0123456789abcdef0123456789abcdef"
      "a2p:capacity"  = "object-storage.stems"
      "a2p:placement" = "aws-dev-eu"
      "managed-by"    = "terraform"
    })
    error_message = "wrong tags"
  }
  assert {
    condition = alltrue([
      aws_s3_bucket_public_access_block.this.block_public_acls, aws_s3_bucket_public_access_block.this.block_public_policy,
      aws_s3_bucket_public_access_block.this.ignore_public_acls, aws_s3_bucket_public_access_block.this.restrict_public_buckets,
    ])
    error_message = "public access is not blocked"
  }
  assert {
    condition = (
      aws_s3_bucket_ownership_controls.this.rule[0].object_ownership == "BucketOwnerEnforced" &&
      one(one(aws_s3_bucket_server_side_encryption_configuration.this.rule).apply_server_side_encryption_by_default).sse_algorithm == "AES256" &&
      aws_s3_bucket_versioning.this.versioning_configuration[0].status == "Enabled"
    )
    error_message = "wrong ownership, encryption or versioning"
  }
  assert {
    condition = (
      length(aws_s3_bucket_lifecycle_configuration.this.rule) == 1 &&
      aws_s3_bucket_lifecycle_configuration.this.rule[0].status == "Enabled" &&
      aws_s3_bucket_lifecycle_configuration.this.rule[0].noncurrent_version_expiration[0].noncurrent_days == 30 &&
      aws_s3_bucket_lifecycle_configuration.this.rule[0].expiration[0].expired_object_delete_marker &&
      aws_s3_bucket_lifecycle_configuration.this.rule[0].abort_incomplete_multipart_upload[0].days_after_initiation == 7
    )
    error_message = "wrong expiry: only former versions end, never an object"
  }
}

# 63 characters are the most that a bucket can have.
run "longest_name" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-3f9a1c20b7e400000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "object-storage"
      name          = "a234567890123456789012345678901234567890"
      resource_name = "a2p-os-a234567890123456789012345678901234567890"
      placement     = "aws-dev-eu"
      settings      = { expire_noncurrent_days = 1 }
    }
  }
  assert {
    condition     = length(aws_s3_bucket.this.bucket) == 60
    error_message = "the name has not 60 characters"
  }
}
