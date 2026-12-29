# A namespace with its quota, for one Capacity, which has a state of its own (ADR-0020). a2p-terraform runs it.
# A version that a file on main names never changes: an improvement is the next directory.
terraform {
  required_version = ">= 1.17.0" # the image says which: a later one must still run this file

  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "3.6.0"
    }
  }
}

variable "capacity" {
  description = "The Capacity, from its file on main."
  type = object({
    uid           = string
    owner         = string
    resource_name = string
    parameters = object({
      cpu_millicores = number
      memory_mib     = number
      pods           = number
    })
  })
}

locals {
  # `find` knows by them whose a resource is.
  annotations = {
    "a2p.chussenot.github.io/owner" = var.capacity.owner
    "a2p.chussenot.github.io/uid"   = var.capacity.uid
  }
}

resource "kubernetes_namespace_v1" "this" {
  metadata {
    name = var.capacity.resource_name
    # scripts/platform.sh down finds what Terraform made by this label.
    labels      = { "app.kubernetes.io/managed-by" = "terraform" }
    annotations = local.annotations
  }
}

resource "kubernetes_resource_quota_v1" "this" {
  metadata {
    name        = "capacity"
    namespace   = kubernetes_namespace_v1.this.metadata[0].name
    annotations = local.annotations
  }
  spec {
    hard = {
      "requests.cpu"    = "${var.capacity.parameters.cpu_millicores}m"
      "requests.memory" = "${var.capacity.parameters.memory_mib}Mi"
      "limits.memory"   = "${var.capacity.parameters.memory_mib}Mi"
      "pods"            = var.capacity.parameters.pods
    }
  }
}

# With a quota, a pod that states no request is refused: these are its defaults.
resource "kubernetes_limit_range_v1" "this" {
  metadata {
    name        = "defaults"
    namespace   = kubernetes_namespace_v1.this.metadata[0].name
    annotations = local.annotations
  }
  spec {
    limit {
      type            = "Container"
      default_request = { cpu = "50m", memory = "64Mi" }
      default         = { memory = "128Mi" }
    }
  }
}

output "health" {
  description = "What exists and does not work, by its address: pending or broken."
  value       = {}
}
