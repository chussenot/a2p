# The use of one bucket by the pods of one ServiceAccount: one Capacity in a project of Google Cloud, with a state of its
# own (ADR-0020, ADR-0022). a2p-terraform runs it. A version that a file on main names never changes: an improvement is the
# next directory.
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
    uid         = string
    owner       = string
    account     = string
    service_uid = string
    parameters = object({
      service         = string
      namespace       = string
      service_account = string
      role            = string
    })
    # The pool of the clusters whose pods are meant. It comes from the pipeline, because no request may choose who is trusted.
    workloads = object({ pool = string })
  })
}

locals {
  # As terraform/modules/gcp/object-storage names it, for the Capacity with this id: a later one of the same name has another.
  bucket    = "a2p-os-${split(".", var.capacity.parameters.service)[1]}-${substr(var.capacity.service_uid, 4, 12)}"
  namespace = "a2p-ns-${var.capacity.parameters.namespace}"
  account   = var.capacity.parameters.service_account
  # The pool that GKE makes for its clusters has another form for the same thing.
  subject = endswith(var.capacity.workloads.pool, ".svc.id.goog") ? "ns/${local.namespace}/sa/${local.account}" : "system:serviceaccount:${local.namespace}:${local.account}"
}

# A name of a bucket does not say its project, and a grant on one of another project would lead a workload there.
data "google_storage_buckets" "service" {
  project = var.capacity.account
  prefix  = local.bucket
}

resource "google_storage_bucket_iam_member" "this" {
  bucket = local.bucket
  role   = var.capacity.parameters.role == "read-write" ? "roles/storage.objectUser" : "roles/storage.objectViewer"
  member = "principal://iam.googleapis.com/${var.capacity.workloads.pool}/subject/${local.subject}"

  # A grant has no label. `find` knows by the title and the description whose it is; the expression is always true.
  condition {
    title       = var.capacity.uid
    description = var.capacity.owner
    expression  = "resource.name.startsWith(\"projects/_/buckets/${local.bucket}\")"
  }

  lifecycle {
    create_before_destroy = true # with another role, the pods are not without any meanwhile
    precondition {
      condition = anytrue([
        for one in coalesce(data.google_storage_buckets.service.buckets, []) : one.name == local.bucket && lookup(one.labels, "a2p-uid", "") == var.capacity.service_uid
      ])
      error_message = "The bucket of the service is not in this project, or belongs to another Capacity."
    }
    precondition {
      condition     = length(local.subject) <= 127
      error_message = "The names of the namespace and of the ServiceAccount are too long together: Google gives no token to a subject of more than 127 characters."
    }
  }
}

output "health" {
  description = "What exists and does not work, by its address: pending or broken."
  value       = {}
}
