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

locals {
  # What agents asked for (capacity/README.md): one file per namespace. One that is not JSON is null.
  requested = {
    for file in fileset("${path.module}/capacity", "*.json") :
    trimsuffix(file, ".json") => try(jsondecode(file("${path.module}/capacity/${file}")), null)
  }
  # jsonencode sorts the keys and keeps the types, so one expression is the whole shape.
  well_formed = {
    for name, request in local.requested : name => request
    if can(regex("^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$", name)) && can(regex(
      "^{\"owner\":\"[^\"]+\",\"parameters\":{\"cpu_millicores\":[1-9][0-9]*,\"memory_mib\":[1-9][0-9]*,\"pods\":[1-9][0-9]*}}$",
      jsonencode(request)
    ))
  }
  capacity = merge(var.capacity, {
    for name, request in local.well_formed : "a2p-ns-${name}" => {
      cpu    = "${request.parameters.cpu_millicores}m"
      memory = "${request.parameters.memory_mib}Mi"
      pods   = request.parameters.pods
      owner  = request.owner
    }
  })
}

resource "kubernetes_namespace_v1" "capacity" {
  for_each = local.capacity

  metadata {
    name = each.key
    # scripts/platform.sh down finds what Terraform made by this label.
    labels = { "app.kubernetes.io/managed-by" = "terraform" }
    # An entry of the variable has no owner.
    annotations = try({ "a2p.chussenot.github.io/owner" = each.value.owner }, null)
  }
}

resource "kubernetes_resource_quota_v1" "capacity" {
  for_each = local.capacity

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
  for_each = local.capacity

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

  precondition {
    condition     = length(local.requested) == length(local.well_formed)
    error_message = "Not a valid name or not the shape terraform/platform/capacity/README.md gives: ${join(", ", [for name in setsubtract(keys(local.requested), keys(local.well_formed)) : "terraform/platform/capacity/${name}.json"])}."
  }
}
