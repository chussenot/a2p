# What the bootstrap declares, with a provider that asks nobody. The policies are in the files beside this one, for a review.
mock_provider "aws" {
  mock_resource "aws_iam_openid_connect_provider" {
    defaults = { arn = "arn:aws:iam::111122223333:oidc-provider/gitlab.example.com" }
  }
}

override_resource {
  target = aws_iam_openid_connect_provider.cluster
  values = { arn = "arn:aws:iam::111122223333:oidc-provider/oidc.example.com/id/a2p" }
}

variables {
  account        = "111122223333"
  region         = "eu-west-1"
  placement      = "aws-dev-eu"
  gitlab_issuer  = "https://gitlab.example.com"
  project        = 4
  cluster_issuer = "https://oidc.example.com/id/a2p"
}

run "declares" {
  assert {
    condition     = alltrue([for command, role in aws_iam_role.job : jsondecode(role.assume_role_policy) == jsondecode(file("trust-${command}.json"))])
    error_message = "a role trusts something else than its trust-*.json says"
  }
  assert {
    condition     = alltrue([for command, policy in aws_iam_role_policy.job : jsondecode(policy.policy) == jsondecode(file("${command}.json"))])
    error_message = "a role may do something else than its file says"
  }
  assert {
    condition     = jsondecode(aws_iam_policy.boundary.policy) == jsondecode(file("boundary.json"))
    error_message = "the boundary is not that of boundary.json"
  }
  assert {
    condition = (
      aws_iam_openid_connect_provider.gitlab.client_id_list == toset(["a2p:aws-dev-eu:plan", "a2p:aws-dev-eu:apply"]) &&
      aws_iam_openid_connect_provider.cluster.client_id_list == toset(["sts.amazonaws.com"])
    )
    error_message = "wrong audiences"
  }
  assert {
    condition = jsondecode(output.place) == {
      provider = "aws", account = "111122223333", region = "eu-west-1", workloads = { issuer = "https://oidc.example.com/id/a2p" }
      roles    = { plan = aws_iam_role.job["plan"].arn, apply = aws_iam_role.job["apply"].arn }
      terraform = {
        backend  = { s3 = { bucket = "a2p-state-111122223333-eu-west-1", key = "capacity/{uid}.tfstate", region = "eu-west-1", use_lockfile = true } }
        provider = { aws = { region = "eu-west-1" } }
      }
    }
    error_message = "wrong place"
  }
  assert {
    condition     = length(aws_iam_role.crossplane) == 0
    error_message = "a placement without Crossplane trusts the cluster to change the account"
  }
}

run "declares_crossplane" {
  variables {
    crossplane = true
  }
  assert {
    condition     = jsondecode(aws_iam_role.crossplane[0].assume_role_policy) == jsondecode(file("trust-crossplane.json"))
    error_message = "the role of Crossplane trusts something else than trust-crossplane.json says"
  }
  assert {
    condition     = jsondecode(aws_iam_role_policy.crossplane[0].policy) == jsondecode(file("crossplane.json"))
    error_message = "the role of Crossplane may do something else than crossplane.json says"
  }
}

# A pattern in an issuer or in a name would be one in a policy.
run "refuses" {
  command = plan
  variables {
    account        = "1111"
    placement      = "aws-*"
    gitlab_issuer  = "https://gitlab.example.com/"
    cluster_issuer = "https://*.example.com"
  }
  expect_failures = [var.account, var.placement, var.gitlab_issuer, var.cluster_issuer]
}
