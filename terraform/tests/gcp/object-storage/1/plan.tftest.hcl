# What the module declares, with a provider that asks nobody. It says nothing of what Google makes of it.
mock_provider "google" {}

variables {
  capacity = {
    uid           = "cap-3f9a1c20b7e400000000000000000000"
    owner         = "agt-0123456789abcdef0123456789abcdef"
    kind          = "object-storage"
    name          = "stems"
    resource_name = "a2p-os-stems"
    placement     = "gcp-dev-eu"
    account       = "a2p-dev"
    region        = "europe-west1"
    settings      = { expire_noncurrent_days = 30, soft_delete_days = 7 }
  }
}

run "plan" {
  command = plan
  assert {
    condition = (
      google_storage_bucket.this.name == "a2p-os-stems-3f9a1c20b7e4" && google_storage_bucket.this.project == "a2p-dev" &&
      google_storage_bucket.this.location == "EUROPE-WEST1" && !google_storage_bucket.this.force_destroy
    )
    error_message = "wrong name or place, or a bucket that ends with its objects"
  }
  assert {
    condition = google_storage_bucket.this.labels == tomap({
      a2p-uid       = "cap-3f9a1c20b7e400000000000000000000"
      a2p-owner     = "agt-0123456789abcdef0123456789abcdef"
      a2p-kind      = "object-storage"
      a2p-name      = "stems"
      a2p-placement = "gcp-dev-eu"
      managed-by    = "terraform"
    })
    error_message = "wrong labels"
  }
  assert {
    condition     = alltrue([for value in values(google_storage_bucket.this.labels) : can(regex("^[a-z0-9_-]{1,63}$", value))])
    error_message = "a label that Google refuses"
  }
  assert {
    condition     = google_storage_bucket.this.uniform_bucket_level_access && google_storage_bucket.this.public_access_prevention == "enforced"
    error_message = "public access is not prevented"
  }
  assert {
    condition = (
      google_storage_bucket.this.versioning[0].enabled && google_storage_bucket.this.soft_delete_policy[0].retention_duration_seconds == 604800 &&
      toset([for rule in google_storage_bucket.this.lifecycle_rule : one(rule.action).type]) == toset(["Delete", "AbortIncompleteMultipartUpload"]) &&
      one([for rule in google_storage_bucket.this.lifecycle_rule : one(rule.condition) if one(rule.action).type == "Delete"]).days_since_noncurrent_time == 30 &&
      one([for rule in google_storage_bucket.this.lifecycle_rule : one(rule.condition) if one(rule.action).type == "Delete"]).with_state == "ARCHIVED"
    )
    error_message = "wrong expiry: only former versions end, never an object"
  }
}

# Google takes a zero, and then nothing that was deleted can be brought back. a2p never writes such a file, but a person can.
run "former_versions_that_end_at_once" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-3f9a1c20b7e400000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "object-storage"
      name          = "stems"
      resource_name = "a2p-os-stems"
      placement     = "gcp-dev-eu"
      account       = "a2p-dev"
      region        = "europe-west1"
      settings      = { expire_noncurrent_days = 0, soft_delete_days = 7 }
    }
  }
  expect_failures = [var.capacity]
}

run "former_versions_for_more_than_a_year" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-3f9a1c20b7e400000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "object-storage"
      name          = "stems"
      resource_name = "a2p-os-stems"
      placement     = "gcp-dev-eu"
      account       = "a2p-dev"
      region        = "europe-west1"
      settings      = { expire_noncurrent_days = 366, soft_delete_days = 7 }
    }
  }
  expect_failures = [var.capacity]
}

run "deleted_objects_that_end_at_once" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-3f9a1c20b7e400000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "object-storage"
      name          = "stems"
      resource_name = "a2p-os-stems"
      placement     = "gcp-dev-eu"
      account       = "a2p-dev"
      region        = "europe-west1"
      settings      = { expire_noncurrent_days = 30, soft_delete_days = 0 }
    }
  }
  expect_failures = [var.capacity]
}

run "deleted_objects_for_more_than_google_keeps" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-3f9a1c20b7e400000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "object-storage"
      name          = "stems"
      resource_name = "a2p-os-stems"
      placement     = "gcp-dev-eu"
      account       = "a2p-dev"
      region        = "europe-west1"
      settings      = { expire_noncurrent_days = 30, soft_delete_days = 91 }
    }
  }
  expect_failures = [var.capacity]
}
