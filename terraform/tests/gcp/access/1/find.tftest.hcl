# What `find` reads in a policy as Google gives it.
mock_provider "google" {
  mock_data "google_storage_buckets" {
    defaults = { buckets = [
      { name = "a2p-os-stems-3f9a1c20b7e4", labels = {}, location = "", self_link = "", storage_class = "" },
      { name = "a2p-os-stems-3f9a1c20b7e4-more", labels = {}, location = "", self_link = "", storage_class = "" },
    ] }
  }
  mock_data "google_storage_bucket_iam_policy" {
    defaults = { policy_data = <<JSON
{"bindings": [
  {"role": "roles/storage.legacyBucketOwner", "members": ["projectOwner:a2p-dev"]},
  {"role": "roles/storage.objectUser", "members": ["principal://iam.googleapis.com/x/subject/other"], "condition": {"title": "cap-88888888888800000000000000000000", "description": "agt-other", "expression": "true"}},
  {"role": "roles/storage.objectViewer", "members": ["principal://iam.googleapis.com/x/subject/y"], "condition": {"title": "cap-77b0e4159c2d00000000000000000000", "description": "agt-0123456789abcdef0123456789abcdef", "expression": "true"}},
  {"role": "roles/storage.objectUser", "members": ["principal://iam.googleapis.com/x/subject/y"], "condition": {"title": "cap-77b0e4159c2d00000000000000000000", "description": "agt-0123456789abcdef0123456789abcdef", "expression": "true"}}
]}
JSON
    }
  }
}

variables {
  capacity = {
    uid         = "cap-77b0e4159c2d00000000000000000000"
    owner       = "agt-0123456789abcdef0123456789abcdef"
    account     = "a2p-dev"
    service_uid = "cap-3f9a1c20b7e400000000000000000000"
    workloads   = { pool = "projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters" }
    parameters  = { service = "object-storage.stems", namespace = "team-a", service_account = "encoder", role = "read-only" }
  }
}

run "one_grant_of_the_capacity" {
  command = plan
  module {
    source = "./find"
  }
  assert {
    condition = output.found == {
      "google_storage_bucket_iam_member.this" = {
        id    = "b/a2p-os-stems-3f9a1c20b7e4 roles/storage.objectViewer principal://iam.googleapis.com/x/subject/y cap-77b0e4159c2d00000000000000000000"
        uid   = "cap-77b0e4159c2d00000000000000000000"
        owner = "agt-0123456789abcdef0123456789abcdef"
      }
    }
    error_message = "find does not name the grant of this Capacity, or names another one"
  }
}

run "no_bucket" {
  command = plan
  module {
    source = "./find"
  }
  override_data {
    target = data.google_storage_buckets.service
    values = { buckets = [] }
  }
  assert {
    condition     = length(output.found) == 0
    error_message = "find names something without a bucket"
  }
}
