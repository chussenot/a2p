# What the module declares, with a provider that asks nobody.
mock_provider "google" {
  mock_data "google_storage_buckets" {
    defaults = { buckets = [{ name = "a2p-os-stems-3f9a1c20b7e4", labels = { a2p-uid = "cap-3f9a1c20b7e400000000000000000000" }, location = "", self_link = "", storage_class = "" }] }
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

run "read_only" {
  command = plan
  assert {
    condition = (
      google_storage_bucket_iam_member.this.bucket == "a2p-os-stems-3f9a1c20b7e4" && google_storage_bucket_iam_member.this.role == "roles/storage.objectViewer" &&
      google_storage_bucket_iam_member.this.member == "principal://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters/subject/system:serviceaccount:a2p-ns-team-a:encoder"
    )
    error_message = "wrong grant"
  }
  assert {
    condition = google_storage_bucket_iam_member.this.condition[0] == {
      title       = "cap-77b0e4159c2d00000000000000000000"
      description = "agt-0123456789abcdef0123456789abcdef"
      expression  = "resource.name.startsWith(\"projects/_/buckets/a2p-os-stems-3f9a1c20b7e4\")"
    }
    error_message = "the grant does not say whose it is"
  }
}

run "read_write_on_gke" {
  command = plan
  variables {
    capacity = {
      uid         = "cap-77b0e4159c2d00000000000000000000"
      owner       = "agt-0123456789abcdef0123456789abcdef"
      account     = "a2p-dev"
      service_uid = "cap-3f9a1c20b7e400000000000000000000"
      workloads   = { pool = "projects/123456789012/locations/global/workloadIdentityPools/a2p-dev.svc.id.goog" }
      parameters  = { service = "object-storage.stems", namespace = "team-a", service_account = "encoder", role = "read-write" }
    }
  }
  assert {
    condition = (
      google_storage_bucket_iam_member.this.role == "roles/storage.objectUser" &&
      google_storage_bucket_iam_member.this.member == "principal://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-dev.svc.id.goog/subject/ns/a2p-ns-team-a/sa/encoder"
    )
    error_message = "wrong grant"
  }
}

# A bucket of that name in another project is not listed in this one.
run "bucket_of_another_project" {
  command = plan
  override_data {
    target = data.google_storage_buckets.service
    values = { buckets = [] }
  }
  expect_failures = [google_storage_bucket_iam_member.this]
}

run "bucket_of_another_capacity" {
  command = plan
  override_data {
    target = data.google_storage_buckets.service
    values = { buckets = [{ name = "a2p-os-stems-3f9a1c20b7e4", labels = { a2p-uid = "cap-99999999999900000000000000000000" }, location = "", self_link = "", storage_class = "" }] }
  }
  expect_failures = [google_storage_bucket_iam_member.this]
}

# Google refuses a subject of more than 127 characters. The longest names that a2p takes, 40 and 63, would give 133.
run "service_account_that_just_fits" {
  command = plan
  variables {
    capacity = {
      uid         = "cap-77b0e4159c2d00000000000000000000"
      owner       = "agt-0123456789abcdef0123456789abcdef"
      account     = "a2p-dev"
      service_uid = "cap-3f9a1c20b7e400000000000000000000"
      workloads   = { pool = "projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters" }
      parameters  = { service = "object-storage.stems", namespace = "nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn", service_account = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", role = "read-only" }
    }
  }
  assert {
    condition     = length(split("/subject/", google_storage_bucket_iam_member.this.member)[1]) == 127
    error_message = "the subject is not as long as this test means"
  }
}

run "service_account_that_is_too_long" {
  command = plan
  variables {
    capacity = {
      uid         = "cap-77b0e4159c2d00000000000000000000"
      owner       = "agt-0123456789abcdef0123456789abcdef"
      account     = "a2p-dev"
      service_uid = "cap-3f9a1c20b7e400000000000000000000"
      workloads   = { pool = "projects/123456789012/locations/global/workloadIdentityPools/a2p-clusters" }
      parameters  = { service = "object-storage.stems", namespace = "nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn", service_account = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", role = "read-only" }
    }
  }
  expect_failures = [google_storage_bucket_iam_member.this]
}
