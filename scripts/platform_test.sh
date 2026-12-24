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

# The image scripts/platform.sh loads for Crossplane is built from these two values.
grep -q '^appVersion: [0-9]' platform/crossplane/Chart.yaml || fail "no appVersion in the Crossplane chart"
grep -q '^  repository: xpkg.crossplane.io/crossplane/crossplane$' platform/crossplane/values.yaml ||
  fail "the Crossplane image repository changed: check images() in scripts/platform.sh"
echo "platform_test: ok"
