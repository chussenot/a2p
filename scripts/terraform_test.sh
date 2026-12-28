#!/usr/bin/env bash
# Checks terraform/ and the pipeline that applies it, without a cluster: the format, the
# configuration, what it plans for an agent's file, and the versions that are written in
# several files.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "terraform_test: $*" >&2; exit 1; }

terraform fmt -check -diff -recursive terraform || fail "run: terraform fmt -recursive terraform"
terraform -chdir=terraform/platform init -backend=false -input=false -lockfile=readonly >/dev/null
terraform -chdir=terraform/platform validate -no-color >/dev/null

# What an agent's file plans, and the files that are refused: in a copy, with a stand-in for
# the cluster.
copy="$(mktemp -d)"
trap 'rm -rf "$copy"' EXIT
cp terraform/platform/*.tf terraform/platform/.terraform.lock.hcl "$copy"
mkdir "$copy/capacity"
cp terraform/platform/capacity/README.md "$copy/capacity"
echo '{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}' >"$copy/capacity/team-a.json"
cat >"$copy/capacity.tftest.hcl" <<'HCL'
mock_provider "kubernetes" {}
run "plan" {
  command = plan
  variables {
    capacity = { by-hand = { cpu = "1", memory = "1Gi", pods = 10 } }
  }
  assert {
    condition = alltrue([
      for made in [kubernetes_namespace_v1.capacity, kubernetes_resource_quota_v1.capacity, kubernetes_limit_range_v1.capacity] :
      join(" ", keys(made)) == "a2p-ns-team-a by-hand"
    ])
    error_message = "not one namespace, quota and limit range per file and per entry of the variable"
  }
  assert {
    condition = (
      kubernetes_namespace_v1.capacity["a2p-ns-team-a"].metadata[0].name == "a2p-ns-team-a" &&
      kubernetes_namespace_v1.capacity["a2p-ns-team-a"].metadata[0].labels == tomap({ "app.kubernetes.io/managed-by" = "terraform" }) &&
      kubernetes_namespace_v1.capacity["a2p-ns-team-a"].metadata[0].annotations == tomap({ "a2p.chussenot.github.io/owner" = "alice" })
    )
    error_message = "wrong namespace"
  }
  assert {
    condition = kubernetes_resource_quota_v1.capacity["a2p-ns-team-a"].spec[0].hard == tomap({
      "requests.cpu" = "500m", "requests.memory" = "512Mi", "limits.memory" = "512Mi", "pods" = "5"
    })
    error_message = "wrong quota"
  }
  assert {
    condition     = kubernetes_limit_range_v1.capacity["a2p-ns-team-a"].metadata[0].namespace == "a2p-ns-team-a"
    error_message = "limit range in the wrong namespace"
  }
  assert {
    condition     = kubernetes_namespace_v1.capacity["by-hand"].metadata[0].annotations == null
    error_message = "an entry of the variable has an owner"
  }
}
HCL
plan() { TF_DATA_DIR="$PWD/terraform/platform/.terraform" terraform -chdir="$copy" test -no-color 2>&1; }
output="$(plan)" || fail "a valid file in terraform/platform/capacity/ is not planned as it should: $output"

refuse() { echo "$2" >"$copy/capacity/$1.json"; refused+=("$1"); }
refused=()
refuse missing '{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512}}'
refuse additional '{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, "ttl": 1}'
refuse additional-parameter '{"owner": "alice", "parameters": {"cpu_millicores": 500, "gpu": 1, "memory_mib": 512, "pods": 5}}'
refuse text '{"owner": "alice", "parameters": {"cpu_millicores": "500", "memory_mib": 512, "pods": 5}}'
refuse fraction '{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 1.5}}'
refuse not-json '{'
refuse Upper "$(cat "$copy/capacity/team-a.json")"
refuse "$(printf 'a%.0s' {1..41})" "$(cat "$copy/capacity/team-a.json")"
if output="$(plan)"; then fail "malformed files in terraform/platform/capacity/ are planned"; fi
for name in "${refused[@]}"; do
  grep -qE "(^|[ │])terraform/platform/capacity/$name\.json[,.]" <<<"$output" || fail "the plan does not name the malformed $name.json: $output"
done
if grep -q 'team-a\.json' <<<"$output"; then fail "the plan names the valid team-a.json: $output"; fi

# A job cannot download anything: its image is known by the versions it was built with.
terraform_version="$(awk -F'"' '$1 == "terraform = " {print $2}' mise.toml)"
kubernetes_version="$(awk -F'"' '$1 ~ /^ +version += $/ {print $2}' terraform/platform/versions.tf)"
grep -qE "^ +image: a2p/terraform:$terraform_version-kubernetes-$kubernetes_version\$" .gitlab-ci.yml ||
  fail ".gitlab-ci.yml does not name the image a2p/terraform:$terraform_version-kubernetes-$kubernetes_version"
grep -qE "default: hashicorp/terraform:$terraform_version\$" templates/terraform.yml ||
  fail "the default image of templates/terraform.yml is not terraform $terraform_version, the one of mise.toml"
[ "$(grep -c '^provider ' terraform/platform/.terraform.lock.hcl)" = 1 ] ||
  fail "terraform/platform has another provider: put its version in the image's tag too, and in this test"

# What keeps a branch that is not merged from applying.
awk '/^  name: terraform-apply$/ {r = 1} r && /accessLevel: ref_protected$/ {ok = 1} /^---/ {r = 0} END {exit !ok}' \
  platform/gitlab-runner/runners.yaml || fail "the runner terraform-apply is not reserved for protected branches"
# `down` finds what Terraform made by the label of its namespaces.
[ "$(grep -ch '^resource "kubernetes_namespace' terraform/platform/*.tf terraform/modules/*/*/*/main.tf | awk '{n += $1} END {print n}')" = \
  "$(grep -ch '"app.kubernetes.io/managed-by" = "terraform"' terraform/platform/*.tf terraform/modules/*/*/*/main.tf | awk '{n += $1} END {print n}')" ] ||
  fail "a namespace in terraform/ lacks the label app.kubernetes.io/managed-by = terraform"
echo "terraform_test: ok"
