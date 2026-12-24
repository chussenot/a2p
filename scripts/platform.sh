#!/usr/bin/env bash
# Argo CD, Crossplane and GitLab in the kind cluster, from the files in platform/.
#
#   scripts/platform.sh up       start the cluster if needed, install Argo CD, let it install
#                                what platform/apps/ lists (Crossplane, GitLab, Crossplane's
#                                provider for GitLab, the GitLab groups, the runner that
#                                applies terraform/), give the provider its token, and wait
#                                until each is healthy: minutes for a first start of GitLab
#   scripts/platform.sh up --no-wait   the same, the waiting left to a background process
#   scripts/platform.sh status   the Applications, their pods and the GitLab groups
#   scripts/platform.sh down     remove them, and what Terraform made, from the cluster;
#                                the cluster stays
#
# Argo CD reads the local checkout, not GitHub: a pod has no outbound network in a
# cloud session. `up` serves the main checkout read-only to the cluster's network
# (git daemon), so Argo CD installs what is COMMITTED on the checked-out branch.
# Crossplane fetches its packages the same way, from a registry `up` runs on this machine.
set -euo pipefail

name="${KIND_CLUSTER:-a2p}"
# Where the checkout is served from: a fixed name in the URL, whatever its directory is called.
dir="${TMPDIR:-/tmp}/a2p-checkout-$(id -u)"
here="$(cd "$(dirname "$0")" && pwd -P)"
platform="$here/../platform"
k() { kubectl --context "kind-$name" "$@"; }
# The registry Crossplane's packages are served from: a container on this machine.
registry_image=ghcr.io/distribution/distribution:3.1.5
# The Applications that hold what agents requested. `up` does not wait for them: a request
# that fails is not the platform's failure. `down` removes them while the platform still runs.
requested=(a2p-caches a2p-groups)

# The Applications of platform/apps/ that `up` waits for.
waited() {
  local app
  for app in "$platform"/apps/*.yaml; do
    app="$(basename "$app" .yaml)"
    [[ " ${requested[*]} " == *" $app "* ]] || echo "$app"
  done
}

# Every image the manifests name: Argo CD's from its manifests, Crossplane's from its
# chart, and those of the plain manifests of any other directory. A chart's templates
# are skipped: their image is an expression, not a name.
images() {
  find "$platform" -name '*.yaml' -not -path "$platform/argocd/*" -not -path "$platform/crossplane/*" \
    -not -path '*/templates/*' -exec awk '{sub(/^ *- /, "")} $1 == "image:" && $2 ~ /^[a-z0-9]/ {print $2}
      $1 == "helper_image" {gsub(/"/, "", $3); print $3}' {} +
  kubectl kustomize "$platform/argocd" | awk '$1 == "image:" {print $2}'
  awk '$1 == "repository:" && !r {r = $2} END {printf "%s:", r}' "$platform/crossplane/values.yaml"
  awk '$1 == "appVersion:" {print "v" $2}' "$platform/crossplane/Chart.yaml"
}

# The image of the Terraform jobs, which .gitlab-ci.yml names: terraform and the providers
# terraform/platform pins. Built here, as a job cannot download them. The image's tag has
# their versions (scripts/terraform_test.sh), so an image the node has is the right one.
load_terraform_image() {
  local image version context
  image="$(awk '$1 == "image:" && $2 ~ /^a2p\/terraform:/ {print $2; exit}' "$here/../.gitlab-ci.yml")"
  if docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1; then return; fi
  version="${image##*:}"
  context="$(mktemp -d)"
  terraform -chdir="$here/../terraform/platform" providers mirror -platform="linux_$(docker version --format '{{.Server.Arch}}')" "$context/providers" >/dev/null
  docker build --quiet --build-arg "TERRAFORM_VERSION=${version%%-*}" --tag "$image" \
    --file "$platform/terraform-image/Dockerfile" "$context" >/dev/null
  rm -rf "$context"
  "$here/kind.sh" load "$image"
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

# Serve every Crossplane package the manifests name from a registry on this machine, at
# the address platform/gitlab-provider/imageconfig.yaml rewrites xpkg.crossplane.io to.
serve_packages() {
  local address ip package path host
  address="$(awk '/rewriteImage:/ {r = 1} r && $1 == "prefix:" {sub(/\/$/, "", $2); print $2}' "$platform/gitlab-provider/imageconfig.yaml")"
  [ -n "$address" ] || { echo "no registry address in platform/gitlab-provider/imageconfig.yaml" >&2; return 1; }
  # On the cluster's network for the pods, on localhost for `docker push`.
  if [ "$(docker inspect "$name-registry" --format '{{.State.Running}}' 2>/dev/null)" != true ]; then
    docker rm --force "$name-registry" >/dev/null 2>&1 || true
    docker run --detach --restart=always --name "$name-registry" --network kind --memory 256m \
      --publish 127.0.0.1::5000 "$registry_image" >/dev/null
  fi
  ip="$(docker inspect "$name-registry" --format '{{.NetworkSettings.Networks.kind.IPAddress}}')"
  host="localhost:$(docker port "$name-registry" 5000/tcp | awk -F: 'NR == 1 {print $NF}')"
  while read -r package; do
    path="${package#xpkg.crossplane.io/}"
    docker image inspect "$package" >/dev/null 2>&1 || docker pull --quiet "$package" >/dev/null
    # Crossplane reads the package from the registry.
    docker tag "$package" "$host/$path"
    docker push --quiet "$host/$path" >/dev/null
    docker rmi "$host/$path" >/dev/null
    # The node runs the provider from the same image, under the rewritten name.
    if ! docker exec "$name-control-plane" crictl inspecti "$address/$path" >/dev/null 2>&1; then
      docker tag "$package" "$address/$path"
      "$here/kind.sh" load "$address/$path"
    fi
  done < <(find "$platform" -name '*.yaml' -exec awk '$1 == "package:" && $2 ~ /^xpkg\.crossplane\.io\// {print $2}' {} + | sort -u)
  k apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Service
metadata: {name: registry, namespace: argocd}
spec:
  clusterIP: ${address%:*}
  ports: [{port: ${address#*:}, targetPort: 5000}]
---
apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata:
  name: registry
  namespace: argocd
  labels: {kubernetes.io/service-name: registry}
addressType: IPv4
ports: [{port: 5000}]
endpoints: [{addresses: ["$ip"]}]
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
    for image in $(images | sort -u); do
      docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1 || missing+=("$image")
    done
    if [ ${#missing[@]} -gt 0 ]; then "$here/kind.sh" load "${missing[@]}"; fi
    load_terraform_image
    # Server-side: one of Argo CD's CRDs is too large for a client-side apply.
    k apply --server-side --force-conflicts -k "$platform/argocd" >/dev/null
    serve_checkout
    serve_packages
    k -n argocd rollout status statefulset/argocd-application-controller deployment/argocd-repo-server --timeout=180s
    k apply -f "$platform/root.yaml"
    wait_app platform
    if [ "${2:-}" = --no-wait ]; then
      # The provider's token needs GitLab, minutes away: the rest goes on in the background.
      setsid nohup "$here/platform.sh" up --background >"$dir/up.log" 2>&1 </dev/null &
      echo "the applications are starting: scripts/platform.sh status (log: $dir/up.log)"
      exit 0
    fi
    # The provider's token is made here, not in git, once GitLab answers.
    wait_app crossplane
    wait_app gitlab
    "$here/gitlab.sh" secret
    for app in $(waited); do wait_app "$app"; done
    ;;
  status)
    k -n argocd get applications
    k get pods -n argocd
    k get pods -n crossplane-system
    k get pods -n gitlab
    k get pods -n gitlab-runner
    k get groups.groups.gitlab.m.crossplane.io --all-namespaces 2>/dev/null || true
    ;;
  down)
    # An `up --no-wait` still at work would put back what this removes.
    pkill -f 'platform\.sh up --background' || true
    # Applications first, while Argo CD runs: it removes what they installed.
    if k get crd applications.argoproj.io >/dev/null 2>&1; then
      # The root one before all, on its own: it would create the others again.
      if k -n argocd get application platform >/dev/null 2>&1; then
        k -n argocd patch application platform --type merge --patch '{"metadata":{"finalizers":null}}' >/dev/null
        k -n argocd delete application platform --timeout=120s
      fi
      # What Terraform made: no pipeline destroys it, and its state goes with the runner.
      k delete namespaces --selector app.kubernetes.io/managed-by=terraform --timeout=120s
      # Then, one after the other, what needs the provider and GitLab to answer.
      for app in "${requested[@]}" gitlab-runner gitlab-groups gitlab-provider; do
        k -n argocd delete application "$app" --ignore-not-found --timeout=180s
      done
      k -n argocd delete applications --all --timeout=120s
    fi
    k delete --ignore-not-found -k "$platform/argocd" --timeout=120s >/dev/null
    k delete namespace crossplane-system --ignore-not-found --timeout=120s
    # Crossplane installs its own CRDs when it starts; nothing else removes them.
    k get crds -o name | { grep 'crossplane\.io$' || true; } | xargs -r kubectl --context "kind-$name" delete --timeout=120s
    # The git daemon `up` started, and no other.
    pkill -f "git.daemon .*--base-path=$dir " || true
    docker rm --force "$name-registry" >/dev/null 2>&1 || true
    ;;
  images) images | sort -u ;; # what `up` would load: for scripts/platform_test.sh
  waited) waited ;;           # what `up` waits for: for scripts/platform_test.sh
  *)
    sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
