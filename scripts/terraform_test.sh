#!/usr/bin/env bash
# Checks terraform/ and the pipeline that applies it, without a cluster: the format, the
# configuration, and the versions that are written in several files.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "terraform_test: $*" >&2; exit 1; }

terraform fmt -check -diff -recursive terraform || fail "run: terraform fmt -recursive terraform"
terraform -chdir=terraform/platform init -backend=false -input=false -lockfile=readonly >/dev/null
terraform -chdir=terraform/platform validate -no-color >/dev/null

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
[ "$(grep -ch '^resource "kubernetes_namespace' terraform/platform/*.tf | awk '{n += $1} END {print n}')" = \
  "$(grep -ch '"app.kubernetes.io/managed-by" = "terraform"' terraform/platform/*.tf | awk '{n += $1} END {print n}')" ] ||
  fail "a namespace in terraform/platform lacks the label app.kubernetes.io/managed-by = terraform"
echo "terraform_test: ok"
