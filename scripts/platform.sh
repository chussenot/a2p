#!/usr/bin/env bash
# Argo CD, Crossplane and GitLab in the kind cluster, from the files in platform/.
#
#   scripts/platform.sh up       start the cluster if needed, install Argo CD, and GitLab if
#                                there is none; send this repository to GitLab, give Argo CD a
#                                token to read it, and let it install what platform/apps/ lists
#                                (GitLab itself, Crossplane, its provider for GitLab and the
#                                provider's token, the GitLab groups, the runner that applies
#                                Terraform, a2p's database). Then wait until each is healthy:
#                                minutes for a first start of GitLab
#   scripts/platform.sh up --no-wait   the same, left to a background process once Argo CD runs
#   scripts/platform.sh status   the Applications, their pods, the GitLab groups, and what is
#                                wrong with Argo CD's access to GitLab
#   scripts/platform.sh repair-gitlab   when a commit broke GitLab, which Argo CD reads: stop
#                                Argo CD, apply platform/gitlab of this checkout, and start
#                                Argo CD again once GitLab's main has the same files. Run it,
#                                send the correction (scripts/gitlab.sh push), run it again
#   scripts/platform.sh load [DIRECTORY]   load the images and packages that the platform/ of
#                                this checkout, or of DIRECTORY, needs
#   scripts/platform.sh down     save GitLab's main and the database a2p, then remove everything,
#                                and what Terraform made, from the cluster; the cluster stays.
#                                It names each attachment that did not end within three minutes
#                                It stops when it cannot save, unless given --no-backup
#
# Argo CD reads the cluster's own GitLab, not GitHub: a pod has no outbound network in a cloud
# session, and GitLab has what agents requested. What it installs is GitLab's main.
# Crossplane fetches its packages from a registry `up` runs on this machine.
set -euo pipefail
shopt -s inherit_errexit # a failure inside $(...) counts too

name="${KIND_CLUSTER:-a2p}"
state="${XDG_STATE_HOME:-$HOME/.local/state}/a2p"
log="$state/platform.log"
here="$(cd "$(dirname "$0")" && pwd -P)"
root="$here/.."
if [ "${1:-}" = load ] && [ -n "${2:-}" ]; then root="$2"; fi
platform="$root/platform"
stopped=a2p.chussenot.github.io/stopped-by # an annotation of Argo CD's controller
k() { kubectl --context "kind-$name" "$@"; }
# The registry Crossplane's packages are served from: a container on this machine.
registry_image=ghcr.io/distribution/distribution:3.1.5
# The Applications that hold what agents requested. `up` does not wait for them: a request
# that fails is not the platform's failure. `down` removes them while the platform still runs.
# The attachments first: each ends with a job inside its service. Then a placement each.
requested=(a2p-attachments)
for app in "$platform"/apps/a2p-placement-*.yaml; do
  [ ! -e "$app" ] || requested+=("$(basename "$app" .yaml)")
done
requested+=(a2p-kafka a2p-rabbitmq a2p-mysql a2p-postgresql a2p-redis a2p-caches a2p-groups)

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
  local charts
  named "$platform" -not -path "$platform/argocd/*" -not -path "$platform/crossplane/*"
  kubectl kustomize "$platform/argocd" | awk '$1 == "image:" {print $2}'
  awk '$1 == "repository:" && !r {r = $2} END {printf "%s:", r}' "$platform/crossplane/values.yaml"
  awk '$1 == "appVersion:" {print "v" $2}' "$platform/crossplane/Chart.yaml"
  charts="$(mktemp -d)"
  listed_charts "$charts"
  named "$charts"
  rm -rf "$charts"
}
# named DIRECTORY [find options]
named() {
  find "$@" -name '*.yaml' -not -path '*/templates/*' -exec awk '{sub(/^ *- /, "")} $1 == "image:" && $2 ~ /^[a-z0-9]/ && $2 !~ /:unbuilt$/ {print $2}
      $1 == "helper_image" {gsub(/"/, "", $3); print $3}' {} +
}
# listed_charts DIRECTORY: the charts of each commit that a placement can have them from (platform/a2p/applications.yaml),
# in a directory with its name. What runs with a former chart must start again on a new node too.
listed_charts() {
  local commit
  for commit in $(grep -hoE '\b[0-9a-f]{40}\b' "$platform/a2p/applications.yaml" 2>/dev/null | sort -u); do
    mkdir "$1/$commit"
    # shellcheck disable=SC2046 # one name on each line, without spaces
    git -C "$here/.." archive "$commit" platform/attach-image $(git -C "$here/.." ls-tree -r --name-only "$commit" -- platform |
      sed -nE 's,^(platform/[a-z-]+)/Chart.yaml$,\1,p' | grep -vx platform/crossplane) | tar -x -C "$1/$commit"
  done
}

# The packages of Crossplane in what an Application of platform/apps/ installs: those of the clouds are large,
# those of AWS have 850 MB, and only a platform with a placement there needs them (scripts/placement.sh).
packages() {
  local app path directories=()
  for app in "$platform"/apps/*.yaml; do
    path="$(awk '$1 == "path:" {print $2}' "$app")"
    [ ! -d "$platform/${path#platform/}" ] || directories+=("$platform/${path#platform/}")
  done
  find "${directories[@]}" -name '*.yaml' -exec awk '$1 == "package:" && $2 ~ /^xpkg\.crossplane\.io\// {print $2}' {} + | sort -u
}

# The image of the Terraform jobs, which .gitlab-ci.yml names: terraform and the providers
# terraform/platform pins. Built here, as a job cannot download them. The image's tag has
# their versions (scripts/terraform_test.sh), so an image the node has is the right one.
load_terraform_image() {
  local image version context
  image="$(awk '$1 == "image:" && $2 ~ /^a2p\/terraform:/ {print $2; exit}' "$root/.gitlab-ci.yml")"
  if docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1; then return; fi
  version="${image##*:}"
  context="$(mktemp -d)"
  terraform -chdir="$root/terraform/platform" providers mirror -platform="linux_$(docker version --format '{{.Server.Arch}}')" "$context/providers" >/dev/null
  docker build --quiet --build-arg "TERRAFORM_VERSION=${version%%-*}" --tag "$image" \
    --file "$platform/terraform-image/Dockerfile" "$context" >/dev/null
  rm -rf "$context"
  "$here/kind.sh" load "$image"
}

# The image of the jobs of a2p-terraform: the program, the root modules and their providers. Its name has a hash of
# what it is built from, which scripts/gitlab.sh writes into the file; a checkout says "unbuilt", and older ones nothing.
load_a2p_terraform_image() {
  local image arch context provider lock data cache="${XDG_CACHE_HOME:-$HOME/.cache}/a2p/terraform-providers"
  image="$(awk '$1 == "image:" && $2 ~ /^a2p\/a2p-terraform:/ {print $2; exit}' "$root/.gitlab-ci.yml")"
  case "$image" in "" | *:unbuilt) return ;; esac
  if docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1; then return; fi
  arch="$(docker version --format '{{.Server.Arch}}')"
  context="$(mktemp -d)"
  CGO_ENABLED=0 GOARCH="$arch" go -C "$root" build -trimpath -o "$context/a2p-terraform" ./cmd/a2p-terraform
  # As `terraform init` leaves them, and not packed: a job would unpack them again for each Capacity.
  mkdir -p "$cache" "$context/providers" "$context/modules"
  # Only what the placements of the pipeline need: the provider of AWS alone has 780 MB.
  for provider in $(grep -oE '"provider": *"[a-z]+"' "$root/.gitlab-ci.yml" | cut -d'"' -f4 | sort -u); do
    for lock in "$root/terraform/modules/$provider"/*/*/.terraform.lock.hcl; do
      data="$(mktemp -d)"
      TF_PLUGIN_CACHE_DIR="$cache" TF_DATA_DIR="$data" terraform -chdir="$(dirname "$lock")" init -backend=false -input=false -lockfile=readonly >/dev/null
      cp -RL "$data/providers/." "$context/providers"
      rm -rf "$data"
    done
    cp -R "$root/terraform/modules/$provider" "$context/modules"
  done
  find "$context/modules" -name .terraform -prune -exec rm -rf {} + # what a `terraform init` by hand left
  docker build --quiet --build-arg "TERRAFORM_VERSION=$(terraform version -json | jq -r .terraform_version)" --tag "$image" \
    --file "$platform/terraform-image/a2p-terraform.Dockerfile" "$context" >/dev/null
  rm -rf "$context"
  "$here/kind.sh" load "$image"
}

# The image of the jobs of an attachment, which platform/attachment/values.yaml names: alpine and
# the kubectl of this machine, as a build cannot download one either. Its tag has their versions
# (scripts/platform_test.sh), so an image that Docker or the node has is the right one. load()
# copies it into the node with the others.
build_attach_image() {
  local image version context
  # A commit from before the attachments has none.
  [ -e "$platform/attachment/values.yaml" ] || return 0
  image="$(awk '$1 == "image:" {print $2}' "$platform/attachment/values.yaml")"
  if docker image inspect "$image" >/dev/null 2>&1 || docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1; then return; fi
  version="${image##*:}"
  context="$(mktemp -d)"
  # Not mise's shim, which is mise: the copy is tried where no mise.toml says what kubectl is.
  install -m 755 "$(mise which kubectl 2>/dev/null || command -v kubectl)" "$context/kubectl"
  if [ "$(cd "$context" && env -i ./kubectl version --client -o json | jq -r .clientVersion.gitVersion)" != "v${version##*-}" ]; then
    rm -rf "$context"
    echo "$image cannot be built: the kubectl of this machine is not the ${version##*-} of its tag" >&2
    return 1
  fi
  docker build --quiet --build-arg "ALPINE_VERSION=${version%%-*}" --tag "$image" \
    --file "$platform/attach-image/Dockerfile" "$context" >/dev/null
  rm -rf "$context"
}

# The image of a2p in the cluster, which platform/a2p-server/ names in the same way as the one of a2p-terraform.
build_a2p_image() {
  local image context
  image="$(cat "$platform"/a2p-server/server.yaml 2>/dev/null | awk '$1 == "image:" {print $2}')"
  case "$image" in "" | *:unbuilt) return 0 ;; esac
  if docker image inspect "$image" >/dev/null 2>&1 || docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1; then return; fi
  context="$(mktemp -d)"
  CGO_ENABLED=0 GOARCH="$(docker version --format '{{.Server.Arch}}')" go -C "$root" build -trimpath \
    -ldflags "-s -w -X main.version=${image##*:}" -o "$context/" ./cmd/a2p ./cmd/a2p-renew
  # The alpine of the attachments, which is on this machine already.
  docker build --quiet --build-arg "ALPINE_VERSION=$(sed -nE 's,^image: a2p/attach:([0-9.]+)-.*,\1,p' "$platform/attachment/values.yaml")" \
    --tag "$image" --file "$platform/a2p-image/Dockerfile" "$context" >/dev/null
  rm -rf "$context"
}

# Serve every Crossplane package the manifests name from a registry on this machine, at
# the address platform/gitlab-provider/imageconfig.yaml rewrites xpkg.crossplane.io to.
serve_packages() {
  local address ip packages package path host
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
  packages="$(packages)"
  for package in $packages; do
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
  done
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

# Load everything the manifests of $root need: a node cannot download it.
load() {
  # Only the images the node lacks: these tags never change, and a load takes seconds.
  local image needed missing=() charts tree
  build_attach_image
  charts="$(mktemp -d)"
  listed_charts "$charts"
  for tree in "$charts"/*; do platform="$tree/platform" build_attach_image; done
  rm -rf "$charts"
  build_a2p_image
  needed="$(images | sort -u)" # not in the loop: it would hide a failure
  for image in $needed; do
    docker exec "$name-control-plane" crictl inspecti "$image" >/dev/null 2>&1 || missing+=("$image")
  done
  if [ ${#missing[@]} -gt 0 ]; then "$here/kind.sh" load "${missing[@]}"; fi
  load_terraform_image
  load_a2p_terraform_image
  # `up` loads before it installs Argo CD.
  k get namespace argocd >/dev/null 2>&1 || k create namespace argocd >/dev/null
  serve_packages
}

# gitlab_has KIND: its name, or nothing. Not inside a test: a call that failed is not "none".
gitlab_has() { k -n gitlab get "$1" gitlab --ignore-not-found -o name; }

# Until GitLab answers. After a restart of the machine Kubernetes still calls it ready for a while.
wait_gitlab() {
  k -n gitlab rollout status deployment/gitlab --timeout=30m
  local url
  url="$("$here/gitlab.sh" url)"
  for _ in $(seq 300); do
    if curl --noproxy '*' -fsS --max-time 10 -o /dev/null "$url/users/sign_in" 2>/dev/null; then return; fi
    sleep 2
  done
  echo "GitLab does not answer at $url" >&2
  return 1
}

# What the database needs and Argo CD must not own, as it could remove it: the namespace its volume
# is in, and the superuser's password.
prepare_database() {
  local found password
  found="$(k get namespace a2p-database --ignore-not-found -o name)"
  [ -n "$found" ] || k create namespace a2p-database
  found="$(k -n a2p-database get secret superuser --ignore-not-found -o name)"
  if [ -z "$found" ]; then
    password="$(openssl rand -hex 32)"
    printf %s "$password" | k -n a2p-database create secret generic superuser --from-file=password=/dev/stdin
  fi
}

# The repair that stopped Argo CD, if any.
repairing() {
  k -n argocd get statefulset argocd-application-controller --ignore-not-found \
    -o jsonpath='{.metadata.annotations}' | jq -r --arg key "$stopped" '.[$key] // empty'
}

# attachments: the names of those that are left.
attachments() {
  local all app
  all="$(k -n argocd get applications -o name)"
  for app in $all; do
    [[ "$app" != */a2p-att-* ]] || echo "$app"
  done
}

# For `down`: removes the attachments, which each end with a job that drops a user in a service: the
# Application a2p-attachments with its children, and those of the placements, whose parents have the
# services too and must not make them again. One whose service does not answer would never end: after
# three minutes those that are left go without their job, and are named, as the services go next with
# their users.
end_attachments() {
  local left app
  for app in "${requested[@]}"; do
    [[ "$app" == a2p-placement-* ]] || continue
    left="$(k -n argocd get application "$app" --ignore-not-found -o name)"
    [ -z "$left" ] || k -n argocd patch application "$app" --type merge --patch '{"operation":null,"spec":{"syncPolicy":null}}' >/dev/null
  done
  if k -n argocd delete application a2p-attachments --ignore-not-found --timeout=180s; then
    left="$(attachments)"
    # shellcheck disable=SC2086 # one word for each
    if [ -z "$left" ] || k -n argocd delete $left --ignore-not-found --timeout=180s; then return; fi
  fi
  left="$(attachments)"
  for app in $left; do
    echo "the attachment ${app##*/a2p-att-} did not end: it is removed without the job that drops its user" >&2
    k -n argocd patch "$app" --type merge --patch '{"metadata":{"finalizers":null}}' >/dev/null
  done
  k -n argocd delete application a2p-attachments --ignore-not-found --timeout=120s
}

source="$(awk '$1 == "repoURL:" {print $2}' "$platform/root.yaml")"
# wait_app NAME: until Argo CD reports the Application healthy and synced with the commit that
# the branch it reads is at in GitLab, not with the one before.
wait_app() {
  local state main branch revision
  for _ in $(seq 900); do
    state="$(k -n argocd get application "$1" -o jsonpath='{.status.sync.status}/{.status.health.status} {.status.sync.comparedTo.source.repoURL} {.status.sync.comparedTo.source.targetRevision} {.status.sync.revision}' 2>/dev/null)" || state=""
    if [[ "$state" == "Synced/Healthy $source "* ]]; then
      read -r _ _ branch revision <<<"$state"
      main="$("$here/gitlab.sh" main "$branch" 2>/dev/null)" || main=""
      if [ -n "$main" ] && [ "$revision" = "$main" ]; then
        echo "application $1: synced and healthy"
        return
      fi
    fi
    sleep 2
  done
  echo "application $1 is not synced and healthy after 30 minutes:" >&2
  k -n argocd get application "$1" -o jsonpath='{.status.sync.status}/{.status.health.status} {.status.conditions[*].message}{"\n"}' >&2
  return 1
}

case "${1:-}" in
  up)
    if [ "${2:-}" = --background ]; then
      trap '[ $? = 0 ] || echo "platform: up failed, see above; correct it and run scripts/platform.sh up again"' EXIT
    fi
    "$here/kind.sh" up
    repair="$(repairing)"
    if [ -n "$repair" ]; then
      echo "Argo CD is stopped by an unfinished repair, and 'up' would undo it: scripts/platform.sh repair-gitlab" >&2
      exit 1
    fi
    load
    # Server-side: one of Argo CD's CRDs is too large for a client-side apply.
    k apply --server-side --force-conflicts -k "$platform/argocd" >/dev/null
    k -n argocd rollout status statefulset/argocd-application-controller deployment/argocd-repo-server --timeout=180s
    if [ "${2:-}" = --no-wait ]; then
      # GitLab is minutes away, and Argo CD reads the rest from it.
      mkdir -p "$state"
      setsid nohup "$here/platform.sh" up --background >"$log" 2>&1 </dev/null &
      echo "the applications are starting: scripts/platform.sh status (log: $log)"
      exit 0
    fi
    # The source of the rest. Only when there is none: Argo CD owns it from then on, and
    # another version than the one it wants would change the volume and be put back.
    deployed="$(gitlab_has deployment)"
    volume="$(gitlab_has pvc)"
    if [ -n "$deployed" ] && [ -z "$volume" ]; then
      # Argo CD can put the Deployment back alone, before it finds that it has no source any more.
      # Made again too: once it has waited too long for its volume, Kubernetes calls it failed.
      k -n gitlab delete deployment gitlab
      deployed=""
    fi
    if [ -z "$deployed" ]; then
      k apply -f "$platform/gitlab"
    fi
    wait_gitlab
    prepare_database
    "$here/gitlab.sh" push
    "$here/gitlab.sh" argocd --if-needed
    k apply -f "$platform/root.yaml"
    wait_app platform
    wait_app crossplane
    # The provider's token is made here, not in git.
    "$here/gitlab.sh" secret
    # What a2p's servers wait for: the number of the project and the database's logins are not known before.
    wait_app a2p
    wait_app a2p-database
    "$here/a2p.sh" cluster
    for app in $(waited); do wait_app "$app"; done
    # A platform installed before 2026-12-26 read the checkout from a daemon on this machine.
    k -n argocd delete service,endpointslice checkout --ignore-not-found
    pkill -f "git.daemon .*--base-path=${TMPDIR:-/tmp}/a2p-checkout-$(id -u) " || true
    rm -rf "${TMPDIR:-/tmp}/a2p-checkout-$(id -u)"
    # The failure of an earlier one in the background is over.
    [ "${2:-}" = --background ] || rm -f "$log"
    ;;
  load) load ;;
  repair-gitlab)
    k -n argocd annotate --overwrite statefulset argocd-application-controller "$stopped=repair-gitlab" >/dev/null
    k -n argocd scale statefulset argocd-application-controller --replicas=0
    k -n argocd wait --for=delete pod --selector app.kubernetes.io/name=argocd-application-controller --timeout=120s
    load
    k apply -f "$platform/gitlab"
    wait_gitlab
    "$here/gitlab.sh" main >/dev/null
    if ! git -C "$root" diff --quiet refs/remotes/gitlab/main -- platform/gitlab; then
      echo "GitLab answers. Its main still has other files in platform/gitlab than this checkout, so Argo CD stays stopped:" >&2
      git -C "$root" --no-pager diff --stat refs/remotes/gitlab/main -- platform/gitlab >&2
      echo "send the correction (scripts/gitlab.sh push), then run this again" >&2
      exit 1
    fi
    k -n argocd scale statefulset argocd-application-controller --replicas=1
    k -n argocd annotate statefulset argocd-application-controller "$stopped-" >/dev/null
    echo "GitLab answers and Argo CD runs again"
    ;;
  status)
    k -n argocd get applications
    k get pods -n argocd
    k get pods -n crossplane-system
    k get pods -n gitlab
    k get pods -n gitlab-runner
    k get pods -n a2p-database
    k get pods -n a2p
    k get groups.groups.gitlab.m.crossplane.io --all-namespaces 2>/dev/null || true
    k -n argocd get secret a2p-repository --ignore-not-found -o json |
      jq -r '"Argo CD\u0027s token for GitLab ends on \(.metadata.annotations["a2p.chussenot.github.io/expires-at"][:10])"'
    # Argo CD keeps saying Synced for minutes when it cannot read GitLab any more.
    k -n argocd get applications -o json | jq -r '.items[] |
      if any(.status.conditions[]?; .type == "ComparisonError") then "WRONG: \(.metadata.name): \(first(.status.conditions[] | select(.type == "ComparisonError")).message)"
      elif (.status.reconciledAt // "1970-01-01T00:00:00Z" | fromdate) < now - 300 then "WRONG: \(.metadata.name) was last compared at \(.status.reconciledAt // "no time")"
      else empty end'
    if [ -n "$(repairing)" ]; then echo "WRONG: Argo CD is stopped by an unfinished repair: scripts/platform.sh repair-gitlab"; fi
    if tail -1 "$log" 2>/dev/null | grep '^platform: '; then echo "(log: $log)"; fi
    ;;
  down)
    # An `up --no-wait` still at work would put back what this removes.
    pkill -f 'platform\.sh up --background' || true
    # The database before GitLab: an import takes from main what was merged in between, never the reverse.
    # The volume, not the pod: without the pod the records are still there, and cannot be saved.
    volume="$(k -n a2p-database get persistentvolumeclaims -o name)"
    if [ "${2:-}" != --no-backup ] && [ -n "$volume" ]; then
      mkdir -p "$state"
      "$here/database.sh" backup "$state/a2p-database-$(date -u +%Y%m%dT%H%M%SZ).dump" ||
        { echo "nothing was removed: the database could not be saved (--no-backup removes it all the same)" >&2; exit 1; }
    fi
    # GitLab's volume is the only place that has what agents requested.
    volume="$(gitlab_has pvc)"
    if [ "${2:-}" != --no-backup ] && [ -n "$volume" ]; then
      mkdir -p "$state"
      "$here/gitlab.sh" backup "$state/gitlab-main-$(date -u +%Y%m%dT%H%M%SZ).bundle" ||
        { echo "nothing was removed: GitLab's main could not be saved. If GitLab does not run, scripts/platform.sh up starts it; --no-backup removes it all the same" >&2; exit 1; }
    fi
    # Applications first, while Argo CD runs: it removes what they installed.
    if k get crd applications.argoproj.io >/dev/null 2>&1; then
      # What is in a cloud would go with its Application: a bucket that is empty, every role of AWS and every grant of Google.
      left="$(k -n argocd get applications.argoproj.io -o json | jq -r '.items[] | select(.spec.source.path // "" | test("^platform/(object-storage|access)-(aws|gcp)$")) | .metadata.name')"
      if [ -n "$left" ]; then
        printf '%s\n' "nothing was removed: Crossplane would remove these from AWS or Google Cloud too. Release them, or delete the cluster alone, which tells no cloud anything (scripts/kind.sh down):" "$left" >&2
        exit 1
      fi
      # The root one before all, on its own: it would create the others again.
      if k -n argocd get application platform >/dev/null 2>&1; then
        k -n argocd patch application platform --type merge --patch '{"metadata":{"finalizers":null}}' >/dev/null
        k -n argocd delete application platform --timeout=120s
      fi
      # What Terraform made: no pipeline destroys it, and its state goes with the runner.
      k delete namespaces --selector app.kubernetes.io/managed-by=terraform --timeout=120s
      # Then, one after the other, what needs the provider and GitLab to answer.
      for app in "${requested[@]}" gitlab-runner gitlab-groups gitlab-provider; do
        if [ "$app" = a2p-attachments ]; then end_attachments; continue; fi
        k -n argocd delete application "$app" --ignore-not-found --timeout=180s
      done
      k -n argocd delete applications --all --timeout=120s
    fi
    k delete --ignore-not-found -k "$platform/argocd" --timeout=120s >/dev/null
    k delete namespace crossplane-system --ignore-not-found --timeout=120s
    # Crossplane installs its own CRDs when it starts; nothing else removes them.
    k get crds -o name | { grep 'crossplane\.io$' || true; } | xargs -r kubectl --context "kind-$name" delete --timeout=120s
    # With GitLab's volume, which Argo CD may not remove.
    k delete namespace gitlab --ignore-not-found --timeout=180s
    k delete namespace a2p-database --ignore-not-found --timeout=180s
    docker rm --force "$name-registry" >/dev/null 2>&1 || true
    ;;
  images) images | sort -u ;; # what `up` would load: for scripts/platform_test.sh
  packages) packages ;;       # and what it would serve: likewise
  waited) waited ;;           # what `up` waits for: for scripts/platform_test.sh
  *)
    sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
