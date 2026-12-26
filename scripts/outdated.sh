#!/usr/bin/env bash
# Print the pinned tools that have a newer release, one Markdown table row each, and
# nothing when all are current: `mise run outdated`, and .github/workflows/tools.yml,
# which keeps an issue open while there are any. Dependabot does not read mise.toml.
#
# Covers the tools of mise.toml and the pins outside it: mise itself, the Ponytail
# tag, the documentation theme, the schema validators, and what platform/ and scripts/platform.sh pin: Argo CD,
# Crossplane, its GitLab provider, GitLab, its runner, PostgreSQL, the Alpine of the attachments'
# jobs and the registry image; the provider of terraform/, and Backstage. How to bump one:
# docs/how-to/development.md, "Bump a pinned tool".
set -euo pipefail
cd "$(dirname "$0")/.."

row() { # NAME PINNED LATEST
  [ -n "$3" ] || { echo "outdated: no latest version found for $1" >&2; exit 1; }
  [ "$2" = "$3" ] || printf '| %s | %s | %s |\n' "$1" "$2" "$3"
}
# The highest vX.Y.Z tag of a repository, asked of git: no API, no token.
github_latest() {
  local tags
  tags="$(git ls-remote --tags --refs --sort=-v:refname "https://github.com/$1" 'v[0-9]*')"
  grep -oE -m1 'refs/tags/v[0-9]+(\.[0-9]+)+$' <<<"$tags" | cut -dv -f2
}

mise outdated --bump --json | python3 -I -c '
import json, sys
for name, tool in sorted(json.load(sys.stdin).items()):
    if name == "kubectl":  # follows the Kubernetes of the node image of kind, not the latest
        continue
    print("|", name, "|", tool["current"], "|", tool["latest"], "|")'
row mise "$(grep -oE -m1 'min_version = "[^"]+' mise.toml | cut -d'"' -f2)" "$(github_latest jdx/mise)"
row "Ponytail plugin" "$(grep -oE -m1 'ponytail#v[0-9.]+' .claude/hooks/session-start.sh | cut -dv -f2)" \
  "$(github_latest DietrichGebert/ponytail)"
row "Argo CD" "$(grep -oE -m1 'argoproj/argocd:v[0-9.]+' platform/argocd/install.yaml | cut -dv -f2)" \
  "$(github_latest argoproj/argo-cd)"
row Backstage "$(grep -oE '[0-9]+(\.[0-9]+)+' backstage/backstage.json)" "$(github_latest backstage/backstage)"
row Crossplane "$(awk '$1 == "appVersion:" {print $2}' platform/crossplane/Chart.yaml)" "$(github_latest crossplane/crossplane)"
row "provider-gitlab" "$(grep -oE -m1 'provider-gitlab:v[0-9.]+' platform/gitlab-provider/provider.yaml | cut -d: -f2 | tr -d v)" \
  "$(github_latest crossplane-contrib/provider-gitlab)"
row "GitLab Runner" "$(grep -oE -m1 'gitlab-runner:alpine-v[0-9.]+' platform/gitlab-runner/deployment.yaml | sed 's/.*-v//')" \
  "$(git ls-remote --tags --refs --sort=-v:refname https://gitlab.com/gitlab-org/gitlab-runner.git 'v[0-9]*' | awk -F'refs/tags/v' '!v && $2 ~ /^[0-9.]+$/ {v = $2} END {print v}')"
row "Terraform's kubernetes provider" "$(awk -F'"' '$1 ~ /^ +version += $/ {print $2}' terraform/platform/versions.tf)" \
  "$(github_latest hashicorp/terraform-provider-kubernetes)"
row "registry (distribution)" "$(grep -oE -m1 'distribution:[0-9.]+' scripts/platform.sh | cut -d: -f2)" \
  "$(github_latest distribution/distribution)"
row PostgreSQL "$(grep -oE -m1 'postgres:[0-9.]+' platform/a2p-database/postgresql.yaml | cut -d: -f2)" \
  "$(git ls-remote --tags --refs --sort=-v:refname https://github.com/postgres/postgres 'REL_*' | awk -F'refs/tags/REL_' '!v && $2 ~ /^[0-9]+_[0-9]+$/ {v = $2; sub("_", ".", v)} END {print v}')"
# The image's own registry: GitLab's mirror on GitHub is weeks behind.
row GitLab "$(grep -oE -m1 'gitlab-ce:[0-9.]+' platform/gitlab/gitlab.yaml | cut -d: -f2)" \
  "$(curl -fsS 'https://hub.docker.com/v2/repositories/gitlab/gitlab-ce/tags?page_size=100&ordering=last_updated' | python3 -I -c '
import json, re, sys
tags = [t["name"] for t in json.load(sys.stdin)["results"]]
print(".".join(map(str, max(tuple(map(int, m.groups())) for t in tags if (m := re.fullmatch(r"(\d+)\.(\d+)\.(\d+)-ce\.0", t))))))')"
# The kubectl of that image is mise.toml's.
row "Alpine (attachments' jobs)" "$(grep -oE -m1 'a2p/attach:[0-9.]+' platform/attachment/values.yaml | cut -d: -f2)" \
  "$(curl -fsS 'https://hub.docker.com/v2/repositories/library/alpine/tags?page_size=100&ordering=last_updated' | python3 -I -c '
import json, re, sys
tags = [t["name"] for t in json.load(sys.stdin)["results"]]
print(".".join(map(str, max(tuple(map(int, t.split("."))) for t in tags if re.fullmatch(r"\d+\.\d+\.\d+", t)))))')"
for package in mkdocs-material jsonschema openapi-spec-validator; do
  row "$package" "$(grep -oE -m1 "\"$package(\[[a-z-]+\])?==[0-9.]+" mise.toml | cut -d= -f3)" \
    "$(curl -fsS "https://pypi.org/pypi/$package/json" | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["info"]["version"])')"
done
