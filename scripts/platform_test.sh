#!/usr/bin/env bash
# Self-test of platform/, without a cluster: what a bump of Argo CD or Crossplane can
# break before anything is installed.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "platform_test: $*" >&2; exit 1; }

built="$(kubectl kustomize platform/argocd)" || fail "platform/argocd does not build"

# A node without outbound network cannot pull: every container must use the loaded image.
[ "$(grep -c 'imagePullPolicy: Always' <<<"$built")" = 0 ] ||
  fail "a container pulls its image at every start: add it to platform/argocd/pull-policy.yaml"
# Each container names one image and, after the patch, one pull policy.
[ "$(grep -cE '^ +(- )?image: [^ ]' <<<"$built")" = "$(grep -c 'imagePullPolicy: IfNotPresent' <<<"$built")" ] ||
  fail "a container has no imagePullPolicy: add it to platform/argocd/pull-policy.yaml"

# Argo CD installs what the Applications point at: each path must be in the repository.
for app in platform/root.yaml platform/apps/*.yaml; do
  path="$(awk '$1 == "path:" {print $2}' "$app")"
  [ -d "$path" ] || fail "$app points at '$path', which is not a directory"
  grep -q 'repoURL: git://checkout.argocd.svc/a2p$' "$app" || fail "$app does not read the local checkout"
done

# Outside the two upstream directories, scripts/platform.sh loads the images the manifests
# name: each must be pinned, and none may be pulled by the node.
while read -r file; do
  loose="$(awk '{sub(/^ *- /, "")} $1 == "image:" && $2 ~ /^[a-z0-9]/ && ($2 !~ /:[^:\/]+$/ || $2 ~ /:latest$/) {print $2}' "$file")"
  [ -z "$loose" ] || fail "$file names an image without a pinned tag: $loose"
  [ "$(grep -cE '^ +(- )?image: [^ ]' "$file")" = "$(grep -c 'imagePullPolicy: IfNotPresent' "$file")" ] ||
    fail "$file: a container has no imagePullPolicy: IfNotPresent"
done < <(find platform -name '*.yaml' -not -path 'platform/argocd/*' -not -path 'platform/crossplane/*' -not -path '*/templates/*')
# What `up` loads includes GitLab's image, taken from its manifest.
grep -q '^gitlab/gitlab-ce:[0-9]' <<<"$(scripts/platform.sh images)" || fail "scripts/platform.sh images does not list GitLab's image"

# Crossplane's packages: pinned, and fetched from the registry on this machine, which
# Crossplane talks HTTP to only at a private address.
while read -r package; do
  grep -qE '^xpkg\.crossplane\.io/[a-z0-9/-]+:v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$package" ||
    fail "a Crossplane package is not xpkg.crossplane.io/NAME:vX.Y.Z, which scripts/platform.sh serves: $package"
done < <(find platform -name '*.yaml' -not -path '*/templates/*' -exec awk '$1 == "package:" {print $2}' {} +)
grep -qE '^    prefix: 10\.96\.[0-9]+\.[0-9]+:[0-9]+/$' platform/gitlab-provider/imageconfig.yaml ||
  fail "the registry of platform/gitlab-provider/imageconfig.yaml is not an address of the cluster's services (10.96.x.y:port/)"
# A group GitLab only schedules for removal would keep its object, and `down`, waiting.
[ "$(grep -c '^kind: Group$' platform/gitlab-groups/*.yaml | awk -F: '{n += $2} END {print n}')" = \
  "$(grep -c 'removeFinalizerOnPendingDeletion: true' platform/gitlab-groups/*.yaml | awk -F: '{n += $2} END {print n}')" ] ||
  fail "a group in platform/gitlab-groups/ lacks removeFinalizerOnPendingDeletion: true"
# A subgroup removed after its parent is never let go: each needs a later sync wave.
awk 'function check() {if (parent && !wave) {bad = 1}; parent = wave = 0}
  FNR == 1 || /^---/ {check()} $1 == "parentIdRef:" {parent = 1} /sync-wave: "[1-9]/ {wave = 1}
  END {check(); exit bad}' platform/gitlab-groups/*.yaml ||
  fail "a subgroup in platform/gitlab-groups/ has no argocd.argoproj.io/sync-wave later than its parent's"

# The image scripts/platform.sh loads for Crossplane is built from these two values.
grep -q '^appVersion: [0-9]' platform/crossplane/Chart.yaml || fail "no appVersion in the Crossplane chart"
grep -q '^  repository: xpkg.crossplane.io/crossplane/crossplane$' platform/crossplane/values.yaml ||
  fail "the Crossplane image repository changed: check images() in scripts/platform.sh"
echo "platform_test: ok"
