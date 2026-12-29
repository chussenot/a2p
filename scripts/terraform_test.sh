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

# The root modules of a2p-terraform, and what prepares an account for them. What one declares is compared with terraform/tests/, by a provider that asks nobody.
modules="$(mktemp -d)"
trap 'rm -rf "$modules"' EXIT
export TF_PLUGIN_CACHE_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/a2p/terraform-providers"
mkdir -p "$TF_PLUGIN_CACHE_DIR"
for module in terraform/modules/*/*/* terraform/bootstrap/*; do
  name="${module#terraform/}"
  copy="$modules/$name"
  mkdir -p "$copy"
  cp -R "$module/." "$copy"
  tests="terraform/tests/${name#modules/}"
  if [ -d "$tests" ]; then cp "$tests"/* "$copy"; fi
  dirs=("$copy")
  # `find` runs with the lock file of its module.
  if [ -d "$copy/find" ]; then
    cp "$module/.terraform.lock.hcl" "$copy/find"
    dirs+=("$copy/find")
  fi
  for dir in "${dirs[@]}"; do
    terraform -chdir="$dir" init -backend=false -input=false -lockfile=readonly >/dev/null
    terraform -chdir="$dir" validate -no-color >/dev/null
  done
  output="$(terraform -chdir="$copy" test -no-color 2>&1)" || fail "$module does not declare what terraform/tests/ says: $output"
done
unset TF_PLUGIN_CACHE_DIR

# What an agent's file plans, and the files that are refused: in a copy, with a stand-in for
# the cluster.
copy="$(mktemp -d)"
trap 'rm -rf "$modules" "$copy"' EXIT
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

# The image with a2p-terraform has the provider of each root module as `init` leaves it, and the program is told that.
[ "$(sed -nE 's/^COPY ([^ ]+) .*/\1/p' platform/terraform-image/a2p-terraform.Dockerfile | paste -sd ' ')" = "providers modules a2p-terraform" ] ||
  fail "the image of a2p-terraform has not the program, the modules and the providers"
# GitLab reads a template before it puts the inputs in: `[a/$[[ inputs.x ]]]` without quotes is no YAML then.
uvx --quiet --with "$(grep -oE -m1 'mkdocs-material==[0-9.]+' mise.toml)" python -I -c '
import sys, yaml
for name in sys.argv[1:]:
    list(yaml.safe_load_all(open(name)))' .gitlab-ci.yml templates/*.yml || fail "GitLab cannot read a file of the pipeline"
grep -qx '      image: a2p/a2p-terraform:unbuilt' .gitlab-ci.yml || fail ".gitlab-ci.yml does not name the image in the way that scripts/gitlab.sh looks for"

# The code that a branch of a2p's account can bring to a plan of terraform/platform: none. What the template does, in a
# repository whose branch changed everything.
work="$copy/work"
git init -q -b main "$work"
git() { command git -C "$work" -c user.name=test -c user.email=test@example.com "$@"; }
mkdir -p "$work/terraform/platform/capacity"
echo main >"$work/terraform/platform/main.tf"
echo old | tee "$work/terraform/platform/capacity/kept.json" "$work/terraform/platform/capacity/gone.json" >/dev/null
echo text >"$work/terraform/platform/capacity/README.md"
git add . && git commit -qm main
git switch -qc request
for file in main.tf extra.tf capacity/README.md capacity/kept.json capacity/new.json; do echo branch >"$work/terraform/platform/$file"; done
ln -s /etc/passwd "$work/terraform/platform/capacity/link.json"
mkdir "$work/terraform/platform/capacity/deep" && echo branch >"$work/terraform/platform/capacity/deep/x.json"
rm "$work/terraform/platform/capacity/gone.json"
git add . && git commit -qm request
git remote add origin "$work"
script="$(sed -n '/^    - |$/,/^    - cd /{s/^      //p}' templates/terraform.yml | sed 's,\$\[\[ inputs.directory \]\],terraform/platform,g')"
echo branch >"$work/terraform/platform/untracked.tf"
(cd "$work" && DATA_ONLY=true CI_DEFAULT_BRANCH=main CI_COMMIT_SHA="$(git rev-parse HEAD)" sh -ec "$script")
[ "$(cd "$work/terraform/platform" && grep -r . . | LC_ALL=C sort | paste -sd ' ')" = \
  "./capacity/README.md:text ./capacity/kept.json:branch ./capacity/new.json:branch ./main.tf:main" ] ||
  fail "the plan of a request of a2p has other files than main's code and the request's: $(cd "$work/terraform/platform" && grep -r . . | sort)"
[ ! -e "$work/terraform/platform/capacity/link.json" ] || fail "a request brings a symbolic link"
unset -f git
# `down` finds what Terraform made by the label of its namespaces.
[ "$(grep -ch '^resource "kubernetes_namespace' terraform/platform/*.tf terraform/modules/*/*/*/main.tf | awk '{n += $1} END {print n}')" = \
  "$(grep -ch '"app.kubernetes.io/managed-by" = "terraform"' terraform/platform/*.tf terraform/modules/*/*/*/main.tf | awk '{n += $1} END {print n}')" ] ||
  fail "a namespace in terraform/ lacks the label app.kubernetes.io/managed-by = terraform"
echo "terraform_test: ok"
