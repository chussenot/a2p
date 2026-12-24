# The Terraform side of the platform. GitLab CI applies this directory once a change is on
# the default branch (.gitlab-ci.yml); nothing else applies it.
terraform {
  required_version = "~> 1.17.0"

  required_providers {
    kubernetes = {
      source = "hashicorp/kubernetes"
      # Pinned: the pipeline's image carries this version, and a job cannot download another.
      version = "3.6.0"
    }
  }

  # In the cluster it describes, so that both are rebuilt together. The access comes from
  # the environment: KUBE_IN_CLUSTER_CONFIG in the pipeline, KUBE_CONFIG_PATH elsewhere.
  backend "kubernetes" {
    namespace     = "terraform"
    secret_suffix = "platform"
  }
}

provider "kubernetes" {}
