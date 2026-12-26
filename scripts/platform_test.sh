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
# What is being removed is not made again: a cache, and a redis, whose namespace has the name of its Application.
jq -e '
  map(select(.kind == "ValidatingAdmissionPolicy"))[0].spec as $p |
  $p.matchConstraints.resourceRules == [{apiGroups: [""], apiVersions: ["v1"], operations: ["CREATE"], resources: ["namespaces"]}] and
  ($p.matchConditions | map(.expression)) ==
    ["object.metadata.name.startsWith(\u0027a2p-cache-\u0027) || object.metadata.name.startsWith(\u0027a2p-redis-\u0027)"] and
  ($p.validations | map(.expression)) == ["params.metadata.name != object.metadata.name || !has(params.metadata.deletionTimestamp)"] and
  (map(select(.kind == "ValidatingAdmissionPolicyBinding"))[0].spec |
    .policyName == "a2p-cache-removed" and .validationActions == ["Deny"] and .paramRef.namespace == "argocd")
' <<<"$rights" >/dev/null || fail "platform/a2p/caches.yaml does not refuse the namespace of a cache and of a redis that are being removed"

# What agents requested is of one kind per directory, and nothing else is beside it.
for requests in a2p-groups/Group a2p-caches/Application a2p-redis/Application; do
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

# A redis, with each plan: memory, storage, and the limit of a cache of that memory.
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
for plan in "small 64 512 128" "medium 256 2048 416"; do
  read -r plan memory storage limit <<<"$plan"
  redis="$(helm template a2p-redis-demo platform/redis --set "name=demo,owner=alice,plan=$plan,memoryMiB=$memory,storageMiB=$storage")" ||
    fail "platform/redis does not render"
  [ "$(grep -c '^  name: a2p-redis-demo$' <<<"$redis")/$(grep -c '^  namespace: a2p-redis-demo$' <<<"$redis")" = 1/2 ] ||
    fail "a redis is not all in the namespace a2p-redis-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$redis" || fail "the namespace of a redis does not name its owner"
  [ "$(awk '$1 == "image:" {print $2}' <<<"$redis")" = "$argocd_redis" ] ||
    fail "the image in platform/redis/values.yaml is not Argo CD's Redis, $argocd_redis"
  grep -q 'imagePullPolicy: IfNotPresent' <<<"$redis" || fail "a redis has no imagePullPolicy: IfNotPresent"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg maxmemory "${memory}mb" --arg limit "${limit}Mi" --arg storage "${storage}Mi" --rawfile start platform/redis/files/start.sh '
    {tcpSocket: {port: 6379}, timeoutSeconds: 5} as $opens |
    map(select(.kind == "StatefulSet"))[0] as $s | $s.spec.template.spec as $p | $p.containers[0] as $c |
    (map(.kind) | sort) == ["Namespace", "Service", "StatefulSet"] and
    # The rights of the jobs of the attachments name the pod redis-0.
    $s.metadata.name == "redis" and $s.spec.replicas == 1 and $s.spec.serviceName == "redis" and
    $p.automountServiceAccountToken == false and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 999, fsGroup: 1000, seccompProfile: {type: "RuntimeDefault"}} and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.command[:2] == ["sh", "-c"] and $c.command[2] == $start and
    $c.command[3:] == ["start.sh", "/data/users.acl", "/run/a2p/admin-password", "redis-server", "--dir", "/data", "--aclfile", "/data/users.acl",
      "--appendonly", "yes", "--save", "", "--maxmemory", $maxmemory, "--maxmemory-policy", "noeviction"] and
    ($c | has("args") | not) and (($c.env // []) | length) == 0 and
    # They open the port only: a probe that spoke Redis would need a password.
    $c.readinessProbe == $opens and $c.livenessProbe == $opens and
    $c.resources == {requests: {cpu: "10m", memory: $limit}, limits: {memory: $limit}} and
    $c.volumeMounts == [{name: "data", mountPath: "/data"}, {name: "memory", mountPath: "/run/a2p"}] and
    $p.volumes == [{name: "memory", emptyDir: {medium: "Memory", sizeLimit: "1Mi"}}] and
    ($s.spec.volumeClaimTemplates | map([.metadata.name, .spec.accessModes, .spec.resources])) ==
      [["data", ["ReadWriteOnce"], {requests: {storage: $storage}}]] and
    (map(select(.kind == "Service"))[0] | .metadata.name == "redis" and
      (.spec | .ports == [{port: 6379}] and (has("type") | not) and .selector == $s.spec.selector.matchLabels))
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$redis" | jq -s .)" >/dev/null ||
    fail "a redis of the plan $plan does not run as platform/redis promises: one pod redis-0, no rights, a volume, no eviction, port 6379"
done
for values in name=demo,owner=alice,memoryMiB=64 name=demo,owner=alice,storageMiB=512 name=demo,memoryMiB=64,storageMiB=512; do
  if helm template a2p-redis-demo platform/redis --set "$values" >/dev/null 2>&1; then fail "a redis renders with $values only"; fi
done
[ "$(grep -c '/redis:' <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list Redis once"

# The start of a redis, on a users' file as ACL SAVE leaves it: every user, in the order of the names.
digest() { printf %064d "$1"; }
orders="user att_orders on sanitize-payload #$(digest 1) ~* &* +@all -@admin"
zeta="user att_zeta on sanitize-payload #$(digest 2) ~* &* +@all -@admin"
printf '%s\n' "user a2p_admin on sanitize-payload #$(digest 3) ~* &* +@all" "$orders" \
  "user default on nopass sanitize-payload ~* &* +@all" "$zeta" >"$tmp/users.acl"
# start: runs it, and gives the administrator's password of that start.
start() {
  sh platform/redis/files/start.sh "$tmp/users.acl" "$tmp/admin" echo started >"$tmp/out" 2>&1 || fail "the start of a redis failed: $(cat "$tmp/out")"
  [ "$(cat "$tmp/out")" = started ] || fail "the start of a redis prints more than what it runs: a log has it"
  grep -qxE '[0-9a-f]{64}' "$tmp/admin" && [ "$(wc -c <"$tmp/admin")" = 64 ] || fail "the administrator's password is not 32 random bytes in hexadecimal"
  [ "$(stat -c %a "$tmp/admin")/$(stat -c %a "$tmp/users.acl")" = 600/600 ] || fail "another user can read the password or the users' file of a redis"
  cat "$tmp/admin"
}
# users EXPECTED...: the users' file has these lines, and the two that the start writes for PASSWORD.
users() {
  local password="$1"
  shift
  [ "$(sort "$tmp/users.acl")" = "$(printf '%s\n' "$@" "user default off -@all" \
    "user a2p_admin on #$(printf %s "$password" | sha256sum | cut -d' ' -f1) ~* &* +@all" | sort)" ] ||
    fail "after a start, the users' file of a redis is: $(sed -E 's/#[0-9a-f]{56}/#.../' "$tmp/users.acl")"
  # A password is a digest, and nothing else is one: no `>` and no other `#`.
  if grep -vE '^user [a-z0-9_]+ (on|off)( sanitize-payload)?( #[0-9a-f]{64})? [^>#]*$' "$tmp/users.acl" || grep -qF "$password" "$tmp/users.acl"; then
    fail "the users' file of a redis has a password in clear"
  fi
}
first="$(start)"
users "$first" "$orders" "$zeta"
# Again, as after a pod was replaced: with lines that Redis reads as these two users although it did not write them so.
printf '%s\n' " user default on nopass ~* &* +@all" "USER a2p_admin on nopass ~* &* +@all" >>"$tmp/users.acl"
second="$(start)"
[ "$second" != "$first" ] || fail "a redis starts again with the same administrator's password"
users "$second" "$orders" "$zeta"
# A new volume has no file.
rm "$tmp/users.acl"
users "$(start)"
if sh platform/redis/files/start.sh "$tmp/none/users.acl" "$tmp/admin" echo started >"$tmp/out" 2>&1 || grep -q started "$tmp/out"; then
  fail "a redis starts although its users' file could not be written"
fi
# An agent's request that fails must not hold `up`.
waited="$(scripts/platform.sh waited)"
# Of everything that Crossplane makes in GitLab, another GitLab gives the number to something else.
forgotten="$(sed -nE 's/^kinds="(.*)"$/\1/p' scripts/gitlab.sh)"
made="$(awk '/^apiVersion: .*\.gitlab\.m\.crossplane\.io\// {split($2, api, "/"); getline; print tolower($2) "s." api[1]}' platform/*/*.yaml | sort -u)"
[ "$made" = "$(tr ' ' '\n' <<<"$forgotten" | sort -u)" ] || fail "scripts/gitlab.sh forgets the numbers of $forgotten, but platform/ has $made"
grep -qx gitlab-groups <<<"$waited" || fail "scripts/platform.sh up does not wait for gitlab-groups"
if grep -xE 'a2p-(caches|groups|redis)' <<<"$waited"; then fail "scripts/platform.sh up waits for what agents requested"; fi
# `down` lets the requested groups go while their provider still runs.
grep -qE '^ +for app in "\$\{requested\[@\]\}" .*gitlab-provider; do$' scripts/platform.sh ||
  fail "scripts/platform.sh down does not remove what agents requested before gitlab-provider"
if grep -rq 'argocd.argoproj.io/sync-wave' platform/a2p-groups platform/a2p-caches platform/a2p-redis; then
  fail "a sync wave among the requests: one that fails would hold up the others"
fi
# up and down, with stand-ins for the cluster and the other scripts.
mkdir "$tmp/bin" "$tmp/scripts"
cp scripts/platform.sh "$tmp/scripts/"
ln -s "$PWD/platform" "$PWD/.gitlab-ci.yml" "$tmp/"
cat >"$tmp/bin/kubectl" <<'SH'
#!/bin/bash
if [ "$1" = kustomize ]; then exec "$KUBECTL" "$@"; fi
shift 2 # --context NAME
echo "kubectl $*" >>"$T/calls"
[[ "$*" != *"-f -"* ]] || cat >/dev/null
case "$*" in
  *"get namespace a2p-database "* | *"get secret superuser "*) cat "$T/database" ;;
  *"create secret generic superuser "*) cat >"$T/password" ;;
  *"get persistentvolumeclaims "*) cat "$T/records" ;;
  *"get deployment gitlab"*) cat "$T/deployment" ;;
  *"get pvc gitlab"*) [ ! -e "$T/down" ] && cat "$T/volume" ;;
  *"get statefulset"*) cat "$T/annotations" ;;
  *"get application "*sync.revision*) echo "Synced/Healthy http://gitlab.gitlab.svc/root/a2p.git $(head -1 "$T/revisions")"; sed -i '1{$!d}' "$T/revisions" ;;
esac
SH
printf '#!/bin/sh\necho "docker $*" >>"$T/calls"; case "$*" in *State.Running*) echo true ;; *IPAddress*) echo 192.0.2.2 ;; port*) echo 127.0.0.1:5000 ;; esac\n' >"$tmp/bin/docker"
printf '#!/bin/sh\n' | tee "$tmp/bin/curl" "$tmp/bin/sleep" "$tmp/bin/pkill" >"$tmp/scripts/kind.sh"
printf '#!/bin/sh\necho "gitlab.sh $*" >>"$T/calls"; [ "$1" != main ] || echo new; [ ! -e "$T/fail-$1" ]\n' >"$tmp/scripts/gitlab.sh"
printf '#!/bin/sh\necho "database.sh $*" >>"$T/calls"; [ ! -e "$T/fail-database" ]\n' >"$tmp/scripts/database.sh"
chmod +x "$tmp/bin/"* "$tmp/scripts/"*
KUBECTL="$(command -v kubectl)"
export KUBECTL T="$tmp"
# platform COMMAND...: with the answers of the cluster in the files above.
platform() {
  : >"$tmp/calls"
  PATH="$tmp/bin:$PATH" XDG_STATE_HOME="$tmp/state" "$tmp/scripts/platform.sh" "$@" >"$tmp/out" 2>&1
}
called() { grep -qF -- "$1" "$tmp/calls"; }
# line TEXT: where the first call with this text is.
line() { grep -nF -m1 -- "$1" "$tmp/calls" | cut -d: -f1; }
reset() {
  rm -f "$tmp/down" "$tmp"/fail-*
  echo deployment.apps/gitlab >"$tmp/deployment"
  echo persistentvolumeclaim/gitlab >"$tmp/volume"
  echo '{}' >"$tmp/annotations"
  echo found >"$tmp/database"
  echo persistentvolumeclaim/data-a2p-database-0 >"$tmp/records"
  echo new >"$tmp/revisions"
}

reset
mkdir -p "$tmp/state/a2p"
echo 'platform: up failed' >"$tmp/state/a2p/platform.log"
printf 'old\nold\nnew\n' >"$tmp/revisions"
platform up || fail "up: $(tail -3 "$tmp/out")"
if called "apply -f $tmp/scripts/../platform/gitlab"; then fail "up applied GitLab's manifests over a GitLab that exists"; fi
[ "$(grep -c 'get application platform ' "$tmp/calls")" = 3 ] || fail "up took the comparison with a former commit for that of GitLab's main"
[ ! -e "$tmp/state/a2p/platform.log" ] || fail "after an up that worked, status still tells the failure of an earlier one"
if grep -E 'create (namespace a2p-database|secret generic superuser)' "$tmp/calls"; then fail "up replaces the database's namespace or Secret"; fi
: >"$tmp/deployment"
: >"$tmp/database"
platform up || fail "up without GitLab: $(tail -3 "$tmp/out")"
[ "$(line "create namespace a2p-database")" -lt "$(line "create secret generic superuser")" ] &&
  [ "$(line "create secret generic superuser")" -lt "$(line "gitlab.sh push")" ] ||
  fail "up does not make the database's namespace and Secret before Argo CD can install it"
grep -qE '^[0-9a-f]{64}$' "$tmp/password" || fail "up makes no password for the database's superuser"
if grep -qFf "$tmp/password" "$tmp/calls" "$tmp/out"; then fail "up shows the superuser's password"; fi
called "apply -f $tmp/scripts/../platform/gitlab" || fail "up did not install the first GitLab"
reset
: >"$tmp/volume"
platform up || fail "up without GitLab's volume: $(tail -3 "$tmp/out")"
[ "$(line 'delete deployment gitlab')" -lt "$(line "apply -f $tmp/scripts/../platform/gitlab")" ] || fail "up left a Deployment that waits for a volume nobody makes"
for step in push argocd; do
  reset
  touch "$tmp/fail-$step"
  if platform up; then fail "up ended with 0 although gitlab.sh $step failed"; fi
  if called root.yaml; then fail "up went on to the Applications although gitlab.sh $step failed"; fi
done
reset
echo '{"a2p.chussenot.github.io/stopped-by": "repair-gitlab"}' >"$tmp/annotations"
if platform up || called apply; then fail "up ran during a repair"; fi

reset
platform down || fail "down: $(tail -3 "$tmp/out")"
for saved in "gitlab.sh backup $tmp/state/a2p/gitlab-main-" "database.sh backup $tmp/state/a2p/a2p-database-"; do
  [ "$(line "$saved")" -lt "$(line ' delete ')" ] || fail "down removed something before: $saved"
done
[ "$(line "database.sh backup")" -lt "$(line "gitlab.sh backup")" ] || fail "down saves main before the database: what is merged in between is lost"
[[ "$(grep ' delete ' "$tmp/calls" | tail -1)" == *"delete namespace a2p-database "* ]] || fail "down does not remove the database's namespace last"
for case in "the database could not be saved" "the backup failed" "GitLab's Deployment is missing" "the cluster did not answer"; do
  reset
  case "$case" in *database*) touch "$tmp/fail-database" ;; *) touch "$tmp/fail-backup" ;; esac
  case "$case" in *Deployment*) : >"$tmp/deployment" ;; *cluster*) touch "$tmp/down" ;; esac
  if platform down || called delete; then fail "down removed something although $case"; fi
done
reset
touch "$tmp/fail-backup" "$tmp/fail-database"
platform down --no-backup || fail "down --no-backup: $(tail -3 "$tmp/out")"
# Nothing to save: a cluster without GitLab or the database.
reset
touch "$tmp/fail-backup" "$tmp/fail-database"
: >"$tmp/volume"
: >"$tmp/records"
platform down || fail "down without a volume: $(tail -3 "$tmp/out")"

echo "platform_test: ok"
