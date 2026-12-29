# What the module declares, with a provider that asks nobody. The policies are in the files beside this one, for a review.
mock_provider "aws" {}

variables {
  capacity = {
    uid           = "cap-77b0e4159c2d00000000000000000000"
    owner         = "agt-0123456789abcdef0123456789abcdef"
    kind          = "access"
    name          = "encoder"
    resource_name = "a2p-acc-encoder"
    placement     = "aws-dev-eu"
    account       = "111122223333"
    service_uid   = "cap-3f9a1c20b7e400000000000000000000"
    workloads     = { issuer = "https://oidc.example.com/id/a2p" }
    parameters    = { service = "object-storage.stems", namespace = "team-a", service_account = "encoder", role = "read-only" }
  }
}

run "read_only" {
  command = plan
  assert {
    condition = (
      aws_iam_role.this.name == "a2p-acc-encoder-77b0e4159c2d" && aws_iam_role.this.path == "/a2p/aws-dev-eu/" &&
      aws_iam_role.this.permissions_boundary == "arn:aws:iam::111122223333:policy/a2p-boundary" && aws_iam_role.this.max_session_duration == 3600
    )
    error_message = "wrong role"
  }
  assert {
    condition = aws_iam_role.this.tags == tomap({
      "a2p:uid"       = "cap-77b0e4159c2d00000000000000000000"
      "a2p:owner"     = "agt-0123456789abcdef0123456789abcdef"
      "a2p:capacity"  = "access.encoder"
      "a2p:placement" = "aws-dev-eu"
      "managed-by"    = "terraform"
    })
    error_message = "wrong tags"
  }
  assert {
    condition     = jsondecode(aws_iam_role.this.assume_role_policy) == jsondecode(file("trust.json"))
    error_message = "the trust is not that of trust.json"
  }
  assert {
    condition     = jsondecode(aws_iam_role_policy.this.policy) == jsondecode(file("read-only.json"))
    error_message = "the policy is not that of read-only.json"
  }
  assert {
    condition = (
      aws_iam_role_policies_exclusive.this.policy_names == toset(["a2p"]) &&
      length(aws_iam_role_policy_attachments_exclusive.this.policy_arns) == 0
    )
    error_message = "the role can keep another policy"
  }
}

run "read_write" {
  command = plan
  variables {
    capacity = {
      uid           = "cap-77b0e4159c2d00000000000000000000"
      owner         = "agt-0123456789abcdef0123456789abcdef"
      kind          = "access"
      name          = "encoder"
      resource_name = "a2p-acc-encoder"
      placement     = "aws-dev-eu"
      account       = "111122223333"
      service_uid   = "cap-3f9a1c20b7e400000000000000000000"
      workloads     = { issuer = "https://oidc.example.com/id/a2p" }
      parameters    = { service = "object-storage.stems", namespace = "team-a", service_account = "encoder", role = "read-write" }
    }
  }
  assert {
    condition     = jsondecode(aws_iam_role_policy.this.policy) == jsondecode(file("read-write.json"))
    error_message = "the policy is not that of read-write.json"
  }
}
