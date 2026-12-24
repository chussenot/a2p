#!/usr/bin/env bash
# Argo CD, Crossplane and GitLab in the kind cluster, from the files in platform/.
#
#   scripts/platform.sh up       start the cluster if needed, install Argo CD, let it install
#                                what platform/apps/ lists (Crossplane, GitLab), and wait
#                                until each is healthy: minutes for a first start of GitLab
#   scripts/platform.sh up --no-wait   the same, without waiting for the applications
#   scripts/platform.sh status   the Applications and their pods
#   scripts/platform.sh down     remove them from the cluster; the cluster stays
#
# Argo CD reads the local checkout, not GitHub: a pod has no outbound network in a
# cloud session. `up` serves the main checkout read-only to the cluster's network
# (git daemon), so Argo CD installs what is COMMITTED on the checked-out branch.
set -euo pipefail

name="${KIND_CLUSTER:-a2p}"
# Where the checkout is served from: a fixed name in the URL, whatever its directory is called.
dir="${TMPDIR:-/tmp}/a2p-checkout-$(id -u)"
here="$(cd "$(dirname "$0")" && pwd -P)"
platform="$here/../platform"
k() { kubectl --context "kind-$name" "$@"; }

# Every image the manifests name: Argo CD's from its manifests, Crossplane's from its
# chart, and those of the plain manifests of any other directory. A chart's templates
# are skipped: their image is an expression, not a name.
images() {
  find "$platform" -name '*.yaml' -not -path "$platform/argocd/*" -not -path "$platform/crossplane/*" \
    -not -path '*/templates/*' -exec awk '{sub(/^ *- /, "")} $1 == "image:" && $2 ~ /^[a-z0-9]/ {print $2}' {} + | sort -u
  kubectl kustomize "$platform/argocd" | awk '$1 == "image:" {print $2}' | sort -u
  awk '$1 == "repository:" && !r {r = $2} END {printf "%s:", r}' "$platform/crossplane/values.yaml"
  awk '$1 == "appVersion:" {print "v" $2}' "$platform/crossplane/Chart.yaml"
}

# Serve the main checkout to the cluster as git://checkout.argocd.svc/a2p.
serve_checkout() {
  local gateway main
  gateway="$(docker network inspect kind --format '{{range .IPAM.Config}}{{.Gateway}} {{end}}' | awk '{for (i = 1; i <= NF; i++) if ($i ~ /^[0-9]+\./) {print $i; exit}}')"
  main="$(dirname "$(git -C "$here" rev-parse --path-format=absolute --git-common-dir)")"
  mkdir -p "$dir"
  ln -sfn "$main" "$dir/a2p"
  if ! git ls-remote "git://$gateway/a2p" HEAD >/dev/null 2>&1; then
    # Reachable from the cluster's network only, and read-only.
    setsid nohup git daemon --listen="$gateway" --base-path="$dir" --export-all --reuseaddr \
      >"$dir/daemon.log" 2>&1 </dev/null &
    sleep 1
    git ls-remote "git://$gateway/a2p" HEAD >/dev/null
  fi
  k apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Service
metadata: {name: checkout, namespace: argocd}
spec:
  ports: [{port: 9418}]
---
apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata:
  name: checkout
  namespace: argocd
  labels: {kubernetes.io/service-name: checkout}
addressType: IPv4
ports: [{port: 9418}]
endpoints: [{addresses: ["$gateway"]}]
YAML
}

# wait_app NAME: until Argo CD reports the Application synced and healthy.
wait_app() {
  for _ in $(seq 900); do
    if [ "$(k -n argocd get application "$1" -o jsonpath='{.status.sync.status}/{.status.health.status}' 2>/dev/null)" = Synced/Healthy ]; then
      echo "application $1: synced and healthy"
      return
    fi
    sleep 2
  done
  echo "application $1 is not synced and healthy after 30 minutes:" >&2
  k -n argocd get application "$1" -o jsonpath='{.status.sync.status}/{.status.health.status} {.status.conditions[*].message}{"\n"}' >&2
  return 1
}

case "${1:-}" in
  up)
    "$here/kind.sh" up
    # Only the images the node lacks: these tags never change, and a load takes seconds.
    missing=()
    for image in $(images); do
      docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1 || missing+=("$image")
    done
    if [ ${#missing[@]} -gt 0 ]; then "$here/kind.sh" load "${missing[@]}"; fi
    # Server-side: one of Argo CD's CRDs is too large for a client-side apply.
    k apply --server-side --force-conflicts -k "$platform/argocd" >/dev/null
    serve_checkout
    k -n argocd rollout status statefulset/argocd-application-controller deployment/argocd-repo-server --timeout=180s
    k apply -f "$platform/root.yaml"
    wait_app platform
    if [ "${2:-}" = --no-wait ]; then
      echo "the applications are starting: scripts/platform.sh status"
      exit 0
    fi
    for app in "$platform"/apps/*.yaml; do wait_app "$(basename "$app" .yaml)"; done
    ;;
  status)
    k -n argocd get applications
    k get pods -n argocd
    k get pods -n crossplane-system
    k get pods -n gitlab
    ;;
  down)
    # Applications first, while Argo CD runs: it removes what they installed.
    if k get crd applications.argoproj.io >/dev/null 2>&1; then
      k -n argocd delete applications --all --timeout=120s
    fi
    k delete --ignore-not-found -k "$platform/argocd" --timeout=120s >/dev/null
    k delete namespace crossplane-system --ignore-not-found --timeout=120s
    # Crossplane installs its own CRDs when it starts; nothing else removes them.
    k get crds -o name | { grep 'crossplane\.io$' || true; } | xargs -r kubectl --context "kind-$name" delete --timeout=120s
    # The git daemon `up` started, and no other.
    pkill -f "git.daemon .*--base-path=$dir " || true
    ;;
  images) images ;; # what `up` would load: for scripts/platform_test.sh
  *)
    sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
