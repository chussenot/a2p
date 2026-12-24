# Example: capacity on the cluster, as a namespace with a quota. To provide more, add an
# entry to `capacity` and merge it.
variable "capacity" {
  description = "Namespaces to provide, and the most that all the pods of each may request."
  type = map(object({
    cpu    = string
    memory = string
    pods   = number
  }))
  default = {
    capacity-sandbox = { cpu = "500m", memory = "512Mi", pods = 5 }
  }
}

resource "kubernetes_namespace_v1" "capacity" {
  for_each = var.capacity

  metadata {
    name = each.key
    # scripts/platform.sh down finds what Terraform made by this label.
    labels = { "app.kubernetes.io/managed-by" = "terraform" }
  }
}

resource "kubernetes_resource_quota_v1" "capacity" {
  for_each = var.capacity

  metadata {
    name      = "capacity"
    namespace = kubernetes_namespace_v1.capacity[each.key].metadata[0].name
  }
  spec {
    hard = {
      "requests.cpu"    = each.value.cpu
      "requests.memory" = each.value.memory
      "limits.memory"   = each.value.memory
      "pods"            = each.value.pods
    }
  }
}

# With a quota, a pod that states no request is refused: these are its defaults.
resource "kubernetes_limit_range_v1" "capacity" {
  for_each = var.capacity

  metadata {
    name      = "defaults"
    namespace = kubernetes_namespace_v1.capacity[each.key].metadata[0].name
  }
  spec {
    limit {
      type            = "Container"
      default_request = { cpu = "50m", memory = "64Mi" }
      default         = { memory = "128Mi" }
    }
  }
}

output "capacity" {
  description = "The namespaces provided."
  value       = sort([for namespace in kubernetes_namespace_v1.capacity : namespace.metadata[0].name])
}
