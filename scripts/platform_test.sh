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
  grep -q '^    repoURL: http://gitlab.gitlab.svc/root/a2p.git$' "$app" && grep -q '^    targetRevision: main$' "$app" ||
    fail "$app does not read GitLab's main"
done

# What agents requested is in GitLab's volume: no commit may remove it.
[ "$(KUBECONFIG=/dev/null kubectl annotate --local -f platform/gitlab test=1 -o json | jq -s '[.[] |
  select(.kind == "Namespace" or .kind == "PersistentVolumeClaim") |
  select(.metadata.annotations["argocd.argoproj.io/sync-options"] == "Prune=false,Delete=false")] | length')" = 2 ] ||
  fail "Argo CD could remove GitLab's namespace or volume"

# a2p's records are in a volume Argo CD does not own: the claim is made from the StatefulSet's
# template and stays when the StatefulSet goes, and `up` makes the namespace and the Secret.
KUBECONFIG=/dev/null kubectl annotate --local -f platform/a2p-database test=1 -o json | jq -s -e '
  (map(.kind) | sort) == ["Service", "StatefulSet"] and all(.[]; .metadata.namespace == "a2p-database") and
  (map(select(.kind == "Service"))[0].spec.ports | map([.port, .nodePort])) == [[5432, 30432]] and
  (map(select(.kind == "StatefulSet"))[0].spec | .template.spec as $p | $p.containers[0] as $c |
    (.persistentVolumeClaimRetentionPolicy.whenDeleted // "Retain") == "Retain" and
    (.persistentVolumeClaimRetentionPolicy.whenScaled // "Retain") == "Retain" and
    .volumeClaimTemplates[0].metadata.name == "data" and
    any($c.volumeMounts[]; .name == "data" and .mountPath == "/var/lib/postgresql") and
    $p.automountServiceAccountToken == false and $p.securityContext.runAsNonRoot and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.resources.requests.memory != null and $c.resources.limits.memory != null and $c.readinessProbe != null)
' >/dev/null || fail "platform/a2p-database: Argo CD could remove the volume, or the pod has more rights than it needs"

# Outside the two upstream directories, scripts/platform.sh loads the images the manifests
# name: each must be pinned, and none may be pulled by the node.
while read -r file; do
  loose="$(awk '{sub(/^ *- /, "")} $1 == "image:" && $2 ~ /^[a-z0-9]/ && ($2 !~ /:[^:\/]+$/ || $2 ~ /:latest$/) {print $2}' "$file")"
  [ -z "$loose" ] || fail "$file names an image without a pinned tag: $loose"
  [ "$(grep -cE '^ +(- )?image: [^ ]' "$file")" = "$(grep -c 'imagePullPolicy: IfNotPresent' "$file")" ] ||
    fail "$file: a container has no imagePullPolicy: IfNotPresent"
done < <(find platform -name '*.yaml' -not -path 'platform/argocd/*' -not -path 'platform/crossplane/*' -not -path '*/templates/*')
# What `up` loads includes GitLab's image, taken from its manifest.
images="$(scripts/platform.sh images)"
grep -q '^gitlab/gitlab-ce:[0-9]' <<<"$images" || fail "scripts/platform.sh images does not list GitLab's image"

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

# `a2p serve` reads the kinds it observes, and nothing else: only `get`, no wildcard, no
# Secret, and no subresource, as `get` on pods/exec runs commands. Its bindings name a role
# of these directories, not one whose rules are elsewhere, and only ServiceAccount a2p/server.
rights="$(KUBECONFIG=/dev/null kubectl annotate --local -f platform/a2p test=1 -o json | jq -s .)" ||
  fail "platform/a2p cannot be read"
jq -e '
  [.[] | select(.kind | test("Role$"))] as $roles |
  ($roles | length > 0) and
  all($roles[]; has("aggregationRule") | not) and
  all($roles[].rules[]; .verbs == ["get"] and (has("nonResourceURLs") | not) and
    all(.apiGroups[], .resources[]; test("[*/]") | not) and all(.resources[]; . != "secrets")) and
  all(.[] | select(.kind | test("RoleBinding$")) | .roleRef;
    . as $ref | any($roles[]; .kind == $ref.kind and .metadata.name == $ref.name)) and
  all(.[] | select(.kind | test("RoleBinding$")) | .subjects[]; [.kind, .namespace, .name] == ["ServiceAccount", "a2p", "server"])
' <<<"$rights" >/dev/null || fail "platform/a2p grants more than get on named kinds, Secrets excluded"

# What agents requested is of one kind per directory, and nothing else is beside it.
for requests in a2p-groups/Group a2p-caches/Application; do
  while read -r file; do
    [ "$file" = "platform/${requests%/*}/README.md" ] || [ "$(jq -r .kind "$file" 2>/dev/null)" = "${requests#*/}" ] ||
      fail "$file is not a ${requests#*/} of an agent"
  done < <(find "platform/${requests%/*}" -type f)
  app="platform/apps/${requests%/*}.yaml"
  for setting in 'prune: true' 'selfHeal: true' 'allowEmpty: true' 'refresh: true' 'limit: 20'; do
    grep -qE "^ +$setting\$" "$app" || fail "$app lacks '$setting'"
  done
done

# The image scripts/platform.sh loads for Crossplane is built from these two values.
grep -q '^appVersion: [0-9]' platform/crossplane/Chart.yaml || fail "no appVersion in the Crossplane chart"
grep -q '^  repository: xpkg.crossplane.io/crossplane/crossplane$' platform/crossplane/values.yaml ||
  fail "the Crossplane image repository changed: check images() in scripts/platform.sh"

# A cache, with the least and the most memory an agent may request.
argocd_redis="$(awk '$1 == "image:" && $2 ~ /\/redis:/ {print $2}' platform/argocd/install.yaml)"
for memory in "16 56" "256 416"; do
  read -r asked limit <<<"$memory"
  cache="$(helm template a2p-cache-demo platform/cache --set "name=demo,owner=alice,memoryMiB=$asked")" ||
    fail "platform/cache does not render"
  # The value after an argument, on the next line of the list.
  [ "$(awk '$2 == "--maxmemory" {getline; print $2}' <<<"$cache")" = "${asked}mb" ] || fail "a cache of $asked MiB has another maxmemory"
  [ "$(awk '$1 == "limits:" {getline; print $1, $2}' <<<"$cache")" = "memory: ${limit}Mi" ] || fail "a cache of $asked MiB is not limited to $limit MiB"
  [ "$(grep -c '^  name: a2p-cache-demo$' <<<"$cache")/$(grep -c '^  namespace: a2p-cache-demo$' <<<"$cache")" = 1/2 ] ||
    fail "a cache is not all in the namespace a2p-cache-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$cache" || fail "the namespace of a cache does not name its owner"
  [ "$(awk '$1 == "image:" {print $2}' <<<"$cache")" = "$argocd_redis" ] ||
    fail "the image in platform/cache/values.yaml is not Argo CD's Redis, $argocd_redis"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg maxmemory "${asked}mb" '
    map(select(.kind == "Deployment"))[0].spec as $d | $d.template.spec as $p | $p.containers[0] as $c |
    $d.replicas == 1 and $d.progressDeadlineSeconds == 60 and
    $p.automountServiceAccountToken == false and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 999, seccompProfile: {type: "RuntimeDefault"}} and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.args == ["--save", "", "--appendonly", "no", "--maxmemory", $maxmemory, "--maxmemory-policy", "allkeys-lru"] and
    (map(select(.kind == "Service"))[0].spec | .ports == [{port: 6379}] and (has("type") | not) and .selector == $d.selector.matchLabels)
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$cache" | jq -s .)" >/dev/null ||
    fail "a cache does not run as platform/cache promises: one pod, no rights, no persistence, port 6379"
  grep -q '^    type: Recreate$' <<<"$cache" || fail "a change of a cache would run two at once"
  grep -q 'imagePullPolicy: IfNotPresent' <<<"$cache" || fail "a cache has no imagePullPolicy: IfNotPresent"
done
[ "$(grep -c '/redis:' <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list Redis once"
# An agent's request that fails must not hold `up`.
waited="$(scripts/platform.sh waited)"
grep -qx gitlab-groups <<<"$waited" || fail "scripts/platform.sh up does not wait for gitlab-groups"
if grep -xE 'a2p-(caches|groups)' <<<"$waited"; then fail "scripts/platform.sh up waits for what agents requested"; fi
# `down` lets the requested groups go while their provider still runs.
grep -qE '^ +for app in "\$\{requested\[@\]\}" .*gitlab-provider; do$' scripts/platform.sh ||
  fail "scripts/platform.sh down does not remove what agents requested before gitlab-provider"
if grep -rq 'argocd.argoproj.io/sync-wave' platform/a2p-groups platform/a2p-caches; then
  fail "a sync wave among the requests: one that fails would hold up the others"
fi

# `up` and `down`, with stand-ins for the cluster and the other scripts, which note each call.
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts" "$tmp/bin"
cp -R platform .gitlab-ci.yml "$tmp/"
cp scripts/platform.sh "$tmp/scripts/"
cat >"$tmp/bin/stand-in" <<'SH'
#!/bin/bash
echo "$(basename "$0") $*" >>"$T/calls"
case "$(basename "$0") $*" in
  *"get application "*) echo "Synced/Healthy http://gitlab.gitlab.svc/root/a2p.git" ;;
  *"get namespace a2p-database "* | *"get secret superuser "*) cat "$T/exists" ;;
  *"create secret generic superuser "*) cat >"$T/password" ;;
  *"get persistentvolumeclaims "*) echo persistentvolumeclaim/data-a2p-database-0 ;;
  "database.sh backup "*) [ ! -e "$T/broken" ] ;;
esac
SH
chmod +x "$tmp/bin/stand-in"
for command in kubectl docker pkill sleep; do ln -s stand-in "$tmp/bin/$command"; done
for script in kind gitlab database; do ln -s ../bin/stand-in "$tmp/scripts/$script.sh"; done
touch "$tmp/exists"
platform() {
  : >"$tmp/calls"
  T="$tmp" TMPDIR="$tmp" XDG_STATE_HOME="$tmp/state" PATH="$tmp/bin:$PATH" "$tmp/scripts/platform.sh" "$@" >"$tmp/out" 2>&1
}
# line TEXT: the first call with this text.
line() { grep -nF -m1 -- "$1" "$tmp/calls" | cut -d: -f1; }

platform up || fail "up: $(cat "$tmp/out")"
[ "$(line "create namespace a2p-database")" -lt "$(line "create secret generic superuser")" ] &&
  [ "$(line "create secret generic superuser")" -lt "$(line "gitlab.sh push")" ] ||
  fail "up does not make the database's namespace and Secret before Argo CD can install it"
grep -qE '^[0-9a-f]{64}$' "$tmp/password" || fail "up makes no password for the database's superuser"
if grep -qFf "$tmp/password" "$tmp/calls" "$tmp/out"; then fail "up shows the superuser's password"; fi
echo found >"$tmp/exists"
platform up || fail "up, again: $(cat "$tmp/out")"
if grep -E 'create (namespace a2p-database|secret generic superuser)' "$tmp/calls"; then fail "up replaces the database's namespace or Secret"; fi

platform down || fail "down: $(cat "$tmp/out")"
[ "$(line "database.sh backup $tmp/state/a2p/a2p-database-")" -lt "$(line " delete ")" ] || fail "down removes something before the database is saved"
[[ "$(grep ' delete ' "$tmp/calls" | tail -1)" == *"delete namespace a2p-database "* ]] || fail "down does not remove the database's namespace last"
touch "$tmp/broken"
if platform down; then fail "down goes on without a backup of the database"; fi
if grep ' delete ' "$tmp/calls"; then fail "down removes something although the database could not be saved"; fi
platform down --no-backup || fail "down --no-backup: $(cat "$tmp/out")"
if grep -F 'database.sh' "$tmp/calls"; then fail "down --no-backup saves the database"; fi
echo "platform_test: ok"
