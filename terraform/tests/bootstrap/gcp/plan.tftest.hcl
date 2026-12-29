# What the bootstrap declares, with a provider that asks nobody. What each account may do is in rights.json, for a review.
mock_provider "google" {
  mock_data "google_project" {
    defaults = { number = "123456789012" }
  }
}

override_resource {
  target = google_iam_workload_identity_pool.this["jobs"]
  values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-jobs" }
}
override_resource {
  target = google_iam_workload_identity_pool.this["workloads"]
  values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-workloads" }
}
override_resource {
  target = google_iam_workload_identity_pool_provider.gitlab
  values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-jobs/providers/gitlab" }
}
override_resource {
  target = google_iam_workload_identity_pool_provider.cluster[0]
  values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster" }
}
override_resource {
  target = google_service_account.this["plan"]
  values = { name = "projects/a2p-dev/serviceAccounts/a2p-plan@a2p-dev.iam.gserviceaccount.com", email = "a2p-plan@a2p-dev.iam.gserviceaccount.com", member = "serviceAccount:a2p-plan@a2p-dev.iam.gserviceaccount.com" }
}
override_resource {
  target = google_service_account.this["apply"]
  values = { name = "projects/a2p-dev/serviceAccounts/a2p-apply@a2p-dev.iam.gserviceaccount.com", email = "a2p-apply@a2p-dev.iam.gserviceaccount.com", member = "serviceAccount:a2p-apply@a2p-dev.iam.gserviceaccount.com" }
}
override_resource {
  target = google_project_iam_custom_role.project["plan"]
  values = { name = "projects/a2p-dev/roles/a2p_plan" }
}
override_resource {
  target = google_project_iam_custom_role.project["apply"]
  values = { name = "projects/a2p-dev/roles/a2p_apply" }
}
override_resource {
  target = google_project_iam_custom_role.buckets["plan"]
  values = { name = "projects/a2p-dev/roles/a2p_plan_buckets" }
}
override_resource {
  target = google_project_iam_custom_role.buckets["apply"]
  values = { name = "projects/a2p-dev/roles/a2p_apply_buckets" }
}

variables {
  account        = "a2p-dev"
  organization   = "999"
  region         = "europe-west1"
  placement      = "gcp-dev-eu"
  gitlab_issuer  = "https://gitlab.example.com"
  project        = 4
  cluster_issuer = "https://oidc.example.com/id/a2p"
}

run "declares" {
  assert {
    condition = (
      google_iam_workload_identity_pool_provider.gitlab.attribute_condition == "assertion.sub.startsWith('job_project_id:4:') && attribute.grant != 'none'" &&
      google_iam_workload_identity_pool_provider.gitlab.attribute_mapping["attribute.grant"] == "assertion.aud == 'a2p:gcp-dev-eu:apply' && assertion.sub == 'job_project_id:4:ref_type:branch:ref:main:ref_protected:true' ? 'apply' : assertion.aud == 'a2p:gcp-dev-eu:plan' ? 'plan' : 'none'" &&
      toset(google_iam_workload_identity_pool_provider.gitlab.oidc[0].allowed_audiences) == toset(["a2p:gcp-dev-eu:apply", "a2p:gcp-dev-eu:plan"])
    )
    error_message = "other jobs are trusted than those of the project of requests, or a branch may apply"
  }
  assert {
    condition = { for command, one in google_service_account_iam_member.job : command => "${one.role} ${one.member}" } == {
      plan  = "roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-jobs/attribute.grant/plan"
      apply = "roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-jobs/attribute.grant/apply"
    }
    error_message = "an account can be used by somebody else than its jobs"
  }
  assert {
    condition = google_iam_workload_identity_pool_provider.cluster[0].attribute_condition == "assertion.sub.startsWith('system:serviceaccount:a2p-ns-')" && (
      google_iam_workload_identity_pool_provider.cluster[0].oidc[0].allowed_audiences == null
    )
    error_message = "a pod outside the namespaces of a2p is known, or a token for somebody else is taken"
  }
  assert {
    condition = jsonencode({ for command in ["plan", "apply"] : command => jsondecode(file("rights.json"))[command] }) == jsonencode({
      for command in ["plan", "apply"] : command => {
        project   = sort(google_project_iam_custom_role.project[command].permissions)
        buckets   = sort(google_project_iam_custom_role.buckets[command].permissions)
        condition = google_project_iam_member.buckets[command].condition[0].expression
        states    = google_storage_bucket_iam_member.state[command].role
      }
    })
    error_message = "an account may do something else than rights.json says"
  }
  assert {
    condition = alltrue([for command in ["plan", "apply"] : (
      google_project_iam_member.project[command].role == "projects/a2p-dev/roles/a2p_${command}" && google_project_iam_member.buckets[command].role == "projects/a2p-dev/roles/a2p_${command}_buckets" &&
      alltrue([for one in [google_project_iam_member.project, google_project_iam_member.buckets, google_storage_bucket_iam_member.state] : one[command].member == "serviceAccount:a2p-${command}@a2p-dev.iam.gserviceaccount.com"])
    )])
    error_message = "an account has the rights of the other"
  }
  assert {
    condition = (
      google_org_policy_custom_constraint.buckets.condition == "resource.name.matches('^a2p-(os|state)-') && resource.location == 'EUROPE-WEST1'" &&
      google_org_policy_custom_constraint.buckets.action_type == "ALLOW" &&
      sort([for one in google_org_policy_policy.enforced : one.name if one.spec[0].rules[0].enforce == "TRUE"]) == sort([
        for rule in [
          google_org_policy_custom_constraint.buckets.name, "iam.disableServiceAccountKeyCreation", "storage.publicAccessPrevention", "storage.secureHttpTransport",
          "storage.uniformBucketLevelAccess", "iam.disableServiceAccountKeyUpload", "iam.automaticIamGrantsForDefaultServiceAccounts",
        ] : "projects/a2p-dev/policies/${rule}"
      ])
    )
    error_message = "the project allows a bucket of another name or in another region, a public one, plain HTTP, a key, or rights that nobody gave"
  }
  assert {
    condition     = can(regex("^custom\\.[A-Za-z0-9]{1,70}$", google_org_policy_custom_constraint.buckets.name))
    error_message = "Google does not take this name for a rule"
  }
  assert {
    condition = jsondecode(output.place) == {
      provider   = "gcp", account = "a2p-dev", region = "europe-west1"
      roles      = { plan = "a2p-plan@a2p-dev.iam.gserviceaccount.com", apply = "a2p-apply@a2p-dev.iam.gserviceaccount.com" }
      federation = "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-jobs/providers/gitlab"
      workloads  = { pool = "projects/123456789012/locations/global/workloadIdentityPools/a2p-workloads" }
      terraform = {
        backend  = { gcs = { bucket = "a2p-state-a2p-dev-europe-west1", prefix = "capacity/{uid}" } }
        provider = { google = { project = "a2p-dev", region = "europe-west1" } }
      }
    }
    error_message = "wrong place"
  }
  assert {
    condition     = output.audience == "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster"
    error_message = "wrong audience"
  }
  assert {
    condition     = output.crossplane == null && keys(google_service_account.this) == ["apply", "plan"] && length(google_iam_workload_identity_pool_provider.crossplane) == 0
    error_message = "a cluster is trusted that nobody asked for"
  }
}

# The pool of GKE is that of its project, and is not made here.
run "declares_for_gke" {
  variables {
    cluster_issuer = null
  }
  assert {
    condition = (
      jsondecode(output.place).workloads.pool == "projects/123456789012/locations/global/workloadIdentityPools/a2p-dev.svc.id.goog" && output.audience == "a2p-dev.svc.id.goog" &&
      keys(google_iam_workload_identity_pool.this) == ["jobs"] && length(google_iam_workload_identity_pool_provider.cluster) == 0
    )
    error_message = "the pods of GKE are not those that are meant"
  }
}

# With Crossplane, one ServiceAccount of its cluster has the rights of the jobs on what a2p made, and none on their states.
run "declares_crossplane" {
  variables {
    crossplane = true
  }
  override_resource {
    target = google_iam_workload_identity_pool.this["crossplane"]
    values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-crossplane" }
  }
  override_resource {
    target = google_iam_workload_identity_pool_provider.crossplane[0]
    values = { name = "projects/123456789012/locations/global/workloadIdentityPools/a2p-crossplane/providers/cluster" }
  }
  override_resource {
    target = google_service_account.this["crossplane"]
    values = { name = "projects/a2p-dev/serviceAccounts/a2p-crossplane@a2p-dev.iam.gserviceaccount.com", email = "a2p-crossplane@a2p-dev.iam.gserviceaccount.com", member = "serviceAccount:a2p-crossplane@a2p-dev.iam.gserviceaccount.com" }
  }
  override_resource {
    target = google_project_iam_custom_role.project["crossplane"]
    values = { name = "projects/a2p-dev/roles/a2p_crossplane" }
  }
  override_resource {
    target = google_project_iam_custom_role.buckets["crossplane"]
    values = { name = "projects/a2p-dev/roles/a2p_crossplane_buckets" }
  }
  assert {
    condition = (
      google_iam_workload_identity_pool_provider.crossplane[0].attribute_condition == "assertion.sub == 'system:serviceaccount:crossplane-system:provider-gcp-storage'" &&
      google_iam_workload_identity_pool_provider.crossplane[0].oidc[0].issuer_uri == "https://oidc.example.com/id/a2p" &&
      google_iam_workload_identity_pool_provider.crossplane[0].oidc[0].allowed_audiences == tolist(["a2p-crossplane"]) &&
      google_service_account_iam_member.crossplane[0].service_account_id == "projects/a2p-dev/serviceAccounts/a2p-crossplane@a2p-dev.iam.gserviceaccount.com" &&
      "${google_service_account_iam_member.crossplane[0].role} ${google_service_account_iam_member.crossplane[0].member}" ==
      "roles/iam.workloadIdentityUser principal://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/a2p-crossplane/subject/system:serviceaccount:crossplane-system:provider-gcp-storage"
    )
    error_message = "the account can be used by somebody else than Crossplane's provider"
  }
  assert {
    condition = jsonencode(jsondecode(file("rights.json")).crossplane) == jsonencode({
      project   = sort(google_project_iam_custom_role.project["crossplane"].permissions)
      buckets   = sort(google_project_iam_custom_role.buckets["crossplane"].permissions)
      condition = google_project_iam_member.buckets["crossplane"].condition[0].expression
      }) && keys(google_storage_bucket_iam_member.state) == ["apply", "plan"] && keys(google_service_account_iam_member.job) == ["apply", "plan"] && (
      google_project_iam_member.project["crossplane"].role == "projects/a2p-dev/roles/a2p_crossplane" && google_project_iam_member.buckets["crossplane"].role == "projects/a2p-dev/roles/a2p_crossplane_buckets" &&
      alltrue([for one in [google_project_iam_member.project, google_project_iam_member.buckets] : one["crossplane"].member == "serviceAccount:a2p-crossplane@a2p-dev.iam.gserviceaccount.com"])
    )
    error_message = "Crossplane may do something else than rights.json says"
  }
  # scripts/placement_test.sh compares what scripts/placement.sh writes with the same file.
  assert {
    condition     = jsondecode(output.crossplane) == jsondecode(file("crossplane.json")) && keys(jsondecode(output.place).roles) == ["apply", "plan"]
    error_message = "wrong credentials for Crossplane, or its account in the place of the jobs"
  }
}

run "crossplane_on_gke_needs_its_issuer" {
  command = plan
  variables {
    cluster_issuer = null
    crossplane     = true
  }
  expect_failures = [var.crossplane]
}

run "crossplane_on_gke" {
  variables {
    cluster_issuer    = null
    crossplane        = true
    crossplane_issuer = "https://container.googleapis.com/v1/projects/a2p-dev/locations/europe-west1/clusters/a2p"
  }
  assert {
    condition = (
      google_iam_workload_identity_pool_provider.crossplane[0].oidc[0].issuer_uri == "https://container.googleapis.com/v1/projects/a2p-dev/locations/europe-west1/clusters/a2p" &&
      keys(google_iam_workload_identity_pool.this) == ["crossplane", "jobs"] && output.audience == "a2p-dev.svc.id.goog"
    )
    error_message = "the cluster of GKE is not the one that is trusted"
  }
}

run "crossplane_in_another_cluster" {
  variables {
    cluster_keys      = "{\"keys\": []}"
    crossplane        = true
    crossplane_issuer = "https://oidc.example.com/id/other"
  }
  assert {
    condition = (
      google_iam_workload_identity_pool_provider.crossplane[0].oidc[0].issuer_uri == "https://oidc.example.com/id/other" && google_iam_workload_identity_pool_provider.crossplane[0].oidc[0].jwks_json == null &&
      google_iam_workload_identity_pool_provider.cluster[0].oidc[0].issuer_uri == "https://oidc.example.com/id/a2p" && google_iam_workload_identity_pool_provider.cluster[0].oidc[0].jwks_json != null
    )
    error_message = "Crossplane is looked for in the cluster of the workloads, or with its keys"
  }
}

# A quote or a pattern in one of these would be one in a condition.
run "refuses" {
  command = plan
  variables {
    account        = "a2p"
    organization   = "example.com"
    region         = "eu"
    placement      = "gcp' || true"
    gitlab_issuer  = "https://gitlab.example.com/"
    cluster_issuer = "https://*.example.com"

    crossplane_issuer = "http://oidc.example.com"
  }
  expect_failures = [var.account, var.organization, var.region, var.placement, var.gitlab_issuer, var.cluster_issuer, var.crossplane_issuer]
}
