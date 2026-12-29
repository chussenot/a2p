# A bucket for one Capacity in a project of Google Cloud, which has a state of its own (ADR-0020). a2p-terraform runs it.
# A version that a file on main names never changes: an improvement is the next directory.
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
    uid           = string
    owner         = string
    kind          = string
    name          = string
    resource_name = string
    placement     = string
    account       = string
    region        = string
    settings = object({
      expire_noncurrent_days = number
      soft_delete_days       = number
    })
  })

  # The limits of an offering, once more: Google takes a zero, and then nothing that was deleted can be brought back.
  validation {
    condition     = var.capacity.settings.expire_noncurrent_days >= 1 && var.capacity.settings.expire_noncurrent_days <= 365
    error_message = "expire_noncurrent_days must be 1 to 365."
  }
  validation {
    condition     = var.capacity.settings.soft_delete_days >= 7 && var.capacity.settings.soft_delete_days <= 90
    error_message = "soft_delete_days must be 7 to 90."
  }
}

resource "google_storage_bucket" "this" {
  # With a part of the id: a later Capacity of the same name does not meet what this one left. Names are those of the
  # whole world here, so another project can have it: then making it fails.
  name     = "${var.capacity.resource_name}-${substr(var.capacity.uid, 4, 12)}"
  project  = var.capacity.account
  location = upper(var.capacity.region) # without one, Google takes all of the United States
  # So the provider does not empty the bucket before it deletes it, and Google refuses while it has an object or a former version.
  force_destroy = false

  uniform_bucket_level_access = true # no object has rights of its own
  public_access_prevention    = "enforced"

  versioning {
    enabled = true
  }

  # What a writer deletes, former versions included, can be brought back for these days, and so can the bucket.
  soft_delete_policy {
    retention_duration_seconds = var.capacity.settings.soft_delete_days * 86400
  }

  lifecycle_rule {
    action {
      type = "Delete"
    }
    condition {
      days_since_noncurrent_time = var.capacity.settings.expire_noncurrent_days
      with_state                 = "ARCHIVED"
    }
  }

  lifecycle_rule {
    action {
      type = "AbortIncompleteMultipartUpload"
    }
    condition {
      age = 7
    }
  }

  # `find` knows by the first two whose a bucket is. A label has no dot, so the kind and the name are two.
  labels = {
    a2p-uid       = var.capacity.uid
    a2p-owner     = var.capacity.owner
    a2p-kind      = var.capacity.kind
    a2p-name      = var.capacity.name
    a2p-placement = var.capacity.placement
    managed-by    = "terraform"
  }
}

output "health" {
  description = "What exists and does not work, by its address: pending or broken."
  value       = {}
}
