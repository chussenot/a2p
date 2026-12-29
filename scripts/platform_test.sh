#!/usr/bin/env bash
# Self-test of platform/, without a cluster: what a bump of Argo CD or Crossplane can
# break before anything is installed.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "platform_test: $*" >&2; exit 1; }
# A placement has the charts of a former commit, and the checkout of a GitHub runner has the last one only.
[ "$(git rev-parse --is-shallow-repository)" = false ] || git fetch --quiet --unshallow origin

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
  # a2p itself, with the names of the images that were built for it, from the branch that no request reaches.
  branch=main
  [ "$app" != platform/apps/a2p-server.yaml ] || branch=pipelines
  grep -q '^    repoURL: http://gitlab.gitlab.svc/root/a2p.git$' "$app" && grep -q "^    targetRevision: $branch$" "$app" ||
    fail "$app does not read GitLab's $branch"
done

# What agents requested is in GitLab's volume: no commit may remove it.
[ "$(KUBECONFIG=/dev/null kubectl annotate --local -f platform/gitlab test=1 -o json | jq -s '[.[] |
  select(.kind == "Namespace" or .kind == "PersistentVolumeClaim") |
  select(.metadata.annotations["argocd.argoproj.io/sync-options"] == "Prune=false,Delete=false")] | length')" = 2 ] ||
  fail "Argo CD could remove GitLab's namespace or volume"

# a2p's records are in a volume Argo CD does not own: the claim is made from the StatefulSet's
# template and stays when the StatefulSet goes, and `up` makes the namespace and the Secret.
KUBECONFIG=/dev/null kubectl annotate --local -f platform/a2p-database test=1 -o json | jq -s -e '
  (map(.kind) | sort) == ["CronJob", "PersistentVolumeClaim", "Service", "StatefulSet"] and all(.[]; .metadata.namespace == "a2p-database") and
  (map(select(.kind == "PersistentVolumeClaim"))[0].metadata.annotations |
    .["argocd.argoproj.io/sync-options"] == "Prune=false,Delete=false" and .["argocd.argoproj.io/ignore-healthcheck"] == "true") and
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

# a2p in the cluster. Every pod has the image that is built for it, no right of a user or of the machine, no token that
# Kubernetes mounts by itself unless it is the renewal's, and a limit on its memory.
served="$(kubectl kustomize platform/a2p-server | KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json | jq -s .)" || fail "platform/a2p-server does not build"
jq -s -e '
  .[0] as $s | .[1] as $d | ($s | map(select(.kind == "Deployment"))[0]) as $server |
  def pods: map({kind, name: .metadata.name, spec: (if .kind == "CronJob" then .spec.jobTemplate.spec.template.spec else .spec.template.spec? end)} | select(.spec));
  ($s | pods | map(.name) | sort) == ["a2p-migrate", "a2p-renew", "a2p-server"] and
  all(($s + $d | pods)[]; (.spec.automountServiceAccountToken == false or .name == "a2p-renew") and .spec.securityContext.runAsNonRoot and
    .spec.securityContext.seccompProfile.type == "RuntimeDefault" and all(.spec.containers[];
      .securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and .resources.limits.memory != null)) and
  all(($s | pods)[]; all(.spec.containers[]; .image == "a2p/a2p:unbuilt")) and
  $server.spec.template.spec.serviceAccountName == "server" and $server.spec.replicas == 2 and $server.spec.strategy.rollingUpdate.maxUnavailable == 0 and
  ($s | map(select(.kind == "PodDisruptionBudget"))[0].spec | .minAvailable == 1 and .selector == $server.spec.selector) and
  ($server.spec.template.spec.containers[0] | .readinessProbe.httpGet.path == "/servez" and .livenessProbe.httpGet.path == "/healthz") and
  # A token that lasts an hour, not the year that Kubernetes writes into the one it mounts by itself.
  any($server.spec.template.spec.volumes[]; .projected.sources[0].serviceAccountToken.expirationSeconds? == 3600) and
  # The number of the token stays with the renewal.
  any($server.spec.template.spec.volumes[]; .secret.secretName? == "a2p-gitlab" and (.secret.items | map(.key)) == ["token", "expires"]) and
  ($s | map(select(.kind == "Job"))[0].metadata.annotations["argocd.argoproj.io/hook"] == "PreSync") and
  # Who renews has two Secrets, by name, and can make, list and delete none.
  ($s | map(select(.kind | test("Role$"))) | map([.kind, .metadata.namespace, .rules]) ==
    [["Role", "a2p", [{apiGroups: [""], resources: ["secrets"], resourceNames: ["a2p-gitlab", "a2p-renewer"], verbs: ["get", "update"]}]]]) and
  ($s | map(select(.kind | test("RoleBinding$"))) | map([.kind, .metadata.namespace, .roleRef.name, .subjects]) ==
    [["RoleBinding", "a2p", "a2p-renewer", [{kind: "ServiceAccount", name: "renewer", namespace: "a2p"}]]])
' <(echo "$served") <(KUBECONFIG=/dev/null kubectl annotate --local -f platform/a2p-database test=1 -o json | jq -s .) >/dev/null ||
  fail "platform/a2p-server or a2p-database: a pod has more rights than it needs, or losing one server would be noticed"
# The configuration names the files that the pod has.
jq -e --argjson served "$served" '($served | map(select(.kind == "Deployment"))[0].spec.template.spec.containers[0].volumeMounts | map(.mountPath)) as $paths |
  [.tls[], .gitlab.token_file, .gitlab.token_expires_file, .kubernetes.ca_file, .kubernetes.token_file, .database.url_file] |
  all(.[]; (split("/")[:-1] | join("/")) as $dir | any($paths[]; . == $dir))' platform/a2p-server/config.json >/dev/null || fail "platform/a2p-server/config.json names a file that no volume has"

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
# What is being removed is not made again: a cache, and a redis, a postgresql, a mysql, a rabbitmq or a kafka, whose namespace has the name of its Application.
jq -e '
  map(select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "a2p-cache-removed"))[0].spec as $p |
  $p.matchConstraints.resourceRules == [{apiGroups: [""], apiVersions: ["v1"], operations: ["CREATE"], resources: ["namespaces"]}] and
  ($p.matchConditions | map(.expression)) ==
    ["object.metadata.name.startsWith(\u0027a2p-cache-\u0027) || object.metadata.name.startsWith(\u0027a2p-redis-\u0027) || " +
      "object.metadata.name.startsWith(\u0027a2p-pg-\u0027) || object.metadata.name.startsWith(\u0027a2p-mysql-\u0027) || " +
      "object.metadata.name.startsWith(\u0027a2p-rmq-\u0027) || object.metadata.name.startsWith(\u0027a2p-kafka-\u0027)"] and
  ($p.validations | map(.expression)) == ["params.metadata.name != object.metadata.name || !has(params.metadata.deletionTimestamp)"] and
  (map(select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == "a2p-cache-removed"))[0].spec |
    .policyName == "a2p-cache-removed" and .validationActions == ["Deny"] and .paramRef.namespace == "argocd")
' <<<"$rights" >/dev/null || fail "platform/a2p/caches.yaml does not refuse the namespace of a cache, of a redis, of a postgresql, of a mysql, of a rabbitmq and of a kafka that are being removed"
# An object of an attachment is made only in a namespace of its owner: by a policy that is closed, so
# its condition must hold for an object without annotations, and whose text names no agent.
jq -e '
  def kinds: [.matchConstraints.resourceRules[] | select(.apiVersions == ["v1"]) | .apiGroups[] as $group | .resources[] | "\($group)/\(.)"] | sort;
  def binding($name): map(select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == $name))[0].spec |
    select(.policyName == $name and .validationActions == ["Deny"] and (has("matchResources") | not));
  map(select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "a2p-attachment-owner"))[0].spec as $p |
  $p.failurePolicy == "Fail" and ($p | has("paramKind") | not) and
  ($p | kinds) == ["/secrets", "/serviceaccounts", "batch/jobs", "rbac.authorization.k8s.io/rolebindings", "rbac.authorization.k8s.io/roles"] and
  all($p.matchConstraints.resourceRules[]; .operations == ["CREATE", "UPDATE"]) and
  ($p.matchConditions | map(.expression)) ==
    ["has(object.metadata.annotations) && \u0027a2p.chussenot.github.io/attachment\u0027 in object.metadata.annotations"] and
  # With the namespace, which a condition cannot read; a namespace or an object without an owner is refused.
  $p.validations == [{message: "this namespace does not belong to the owner of the attachment", expression: (
    "has(namespaceObject.metadata.annotations) && " +
    "\u0027a2p.chussenot.github.io/owner\u0027 in namespaceObject.metadata.annotations && " +
    "\u0027a2p.chussenot.github.io/owner\u0027 in object.metadata.annotations && " +
    "namespaceObject.metadata.annotations[\u0027a2p.chussenot.github.io/owner\u0027] == object.metadata.annotations[\u0027a2p.chussenot.github.io/owner\u0027]")}] and
  (binding("a2p-attachment-owner") | has("paramRef") | not) and
  # What a repair would make again while an attachment is deleted; the job that drops the user is a hook, and is made then.
  (map(select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "a2p-attachment-removed"))[0].spec as $r |
    $r.failurePolicy == "Ignore" and $r.paramKind == {apiVersion: "argoproj.io/v1alpha1", kind: "Application"} and
    ($r | kinds) == ["/secrets", "/serviceaccounts", "rbac.authorization.k8s.io/rolebindings", "rbac.authorization.k8s.io/roles"] and
    all($r.matchConstraints.resourceRules[]; .operations == ["CREATE"]) and
    ($r.matchConditions | map(.expression)) == ["has(object.metadata.annotations) && " +
      "\u0027a2p.chussenot.github.io/attachment\u0027 in object.metadata.annotations && " +
      "!(\u0027argocd.argoproj.io/hook\u0027 in object.metadata.annotations)"] and
    ($r.validations | map(.expression)) == ["params.metadata.name != \u0027a2p-att-\u0027 + " +
      "object.metadata.annotations[\u0027a2p.chussenot.github.io/attachment\u0027] || !has(params.metadata.deletionTimestamp)"]) and
  binding("a2p-attachment-removed").paramRef == {namespace: "argocd", selector: {}, parameterNotFoundAction: "Allow"} and
  # No synchronization begins during the deletion; one that goes on is not touched, nor is the removal of a finalizer.
  (map(select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "a2p-attachment-ending"))[0].spec as $e |
    $e.failurePolicy == "Ignore" and
    $e.matchConstraints.resourceRules == [{apiGroups: ["argoproj.io"], apiVersions: ["v1alpha1"], operations: ["UPDATE"], resources: ["applications"]}] and
    ($e.matchConditions | map(.expression)) == ["object.metadata.name.startsWith(\u0027a2p-att-\u0027)"] and
    ($e.validations | map(.expression)) == ["!has(object.metadata.deletionTimestamp) || !has(object.operation) || has(oldObject.operation)"]) and
  (binding("a2p-attachment-ending") | has("paramRef") | not)
' <<<"$rights" >/dev/null ||
  fail "platform/a2p/attachments.yaml does not keep the objects of an attachment with its owner, or lets a removed attachment be made again"

# An Application of an agent is only what a2p would have written: a policy that is closed, also when what it
# compares with is not there, and that leaves out what the root delivered, no name alone, and nothing that is being deleted.
# What it refuses is tried on the cluster (scripts/e2e.py, placements).
jq -e '
  map(select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == "a2p-application"))[0].spec as $p |
  $p.failurePolicy == "Fail" and
  $p.matchConstraints.resourceRules == [{apiGroups: ["argoproj.io"], apiVersions: ["*"], operations: ["CREATE", "UPDATE"], resources: ["applications"]}] and
  ($p.matchConditions | map(.expression)) == ["oldObject == null || object.spec != oldObject.spec || " +
      "[\u0027a2p.chussenot.github.io/owner\u0027, \u0027argocd.argoproj.io/tracking-id\u0027, \u0027kubectl.kubernetes.io/last-applied-configuration\u0027, \u0027argocd.argoproj.io/sync-options\u0027].exists(name, " +
      "object.metadata.?annotations[?name].orValue(\u0027\u0027) != oldObject.metadata.?annotations[?name].orValue(\u0027\u0027))",
    "object.metadata.?annotations[?\u0027argocd.argoproj.io/tracking-id\u0027].orValue(\u0027\u0027) != " +
      "(object.metadata.name == \u0027platform\u0027 ? \u0027\u0027 : \u0027platform:argoproj.io/Application:argocd/\u0027 + object.metadata.name)"] and
  (map(select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == "a2p-application"))[0].spec) == {policyName: "a2p-application",
    paramRef: {name: "a2p-applications", namespace: "argocd", parameterNotFoundAction: "Deny"}, validationActions: ["Deny"]}
' <<<"$rights" >/dev/null || fail "platform/a2p/applications.yaml lets an Application through that is not compared"
lists="$(jq -c 'map(select(.kind == "ConfigMap" and .metadata.name == "a2p-applications"))[0].data' <<<"$rights")"
[ "$(jq -r 'keys[] | select(startswith("parent.")) | ltrimstr("parent.")' <<<"$lists")" = "$(grep -lx '  project: a2p-requests' platform/*/*.yaml | xargs -n1 basename -s .yaml | sort)" ] ||
  fail "platform/a2p/applications.yaml does not list the Applications of platform/apps/, and of the directories of other clusters, that are in the project a2p-requests"
jq -r 'to_entries[] | select(.key | startswith("chart.")) | "\(.key | ltrimstr("chart.")) \(.value)"' <<<"$lists" | while read -r chart _ values; do
  # The image is not one of them, nor is anything else that decides what runs.
  [ "$(tr ' ' '\n' <<<"$values" | sort)" = "$(sed -nE 's/^([a-zA-Z]+):.*/\1/p' "platform/$chart/values.yaml" | grep -vx image | sort)" ] ||
    fail "platform/a2p/applications.yaml has other values for the chart $chart than platform/$chart/values.yaml"
done
# A placement has the charts of a commit, not of a branch: a new one is given to a Capacity by its file (scripts/rollout.sh).
jq -r 'to_entries[] | select(.key | startswith("parent.a2p-placement-")).value' <<<"$lists" | while read -r _ _ revision charts; do
  [[ "$revision" =~ ^[0-9a-f]{40}$ ]] && git merge-base --is-ancestor "$revision" HEAD || fail "platform/a2p/applications.yaml lists $revision, which is no commit of this history"
  for chart in $charts; do git cat-file -e "$revision:platform/$chart/Chart.yaml" || fail "the commit $revision has no chart $chart"; done
done
# What agents asked for is an Application, and what one installs in a placement has no right for the whole cluster.
jq -e 'map(select(.kind == "AppProject")) | (map(select(.metadata.name == "a2p-requests"))[0].spec | has("clusterResourceWhitelist") | not) and
  map(select(.metadata.name == "a2p-requests"))[0].spec.namespaceResourceWhitelist == [{group: "argoproj.io", kind: "Application"}] and
  (map(select(.metadata.name == "a2p-groups"))[0].spec | has("clusterResourceWhitelist") | not) and
  map(select(.metadata.name == "a2p-groups"))[0].spec.namespaceResourceWhitelist == [{group: "groups.gitlab.m.crossplane.io", kind: "Group"}] and
  all(.[]; .metadata.namespace == "argocd" and .spec.sourceRepos == ["http://gitlab.gitlab.svc/root/a2p.git"] and
    all(.spec.destinations[]; .server == "https://kubernetes.default.svc") and
    (.metadata.name as $project | [.spec.destinations[].namespace] | if $project == "a2p-requests" then . == ["argocd"]
      elif $project == "a2p-groups" then . == ["a2p-groups"] else .[0] == "" and all(.[1:][]; test("^a2p-[a-z]+-\\*$")) end) and
    all(.spec.clusterResourceWhitelist // [] | .[]; .kind == "Namespace" and (.name | test("^a2p-[a-z]+-\\*$"))) and
    ((.metadata.name | IN("a2p-requests", "a2p-groups")) or all(.spec.namespaceResourceWhitelist[]; .group != "argoproj.io" and .kind != "*" and .group != "*")))
' <<<"$rights" >/dev/null || fail "platform/a2p/projects.yaml allows more than Applications or groups to requests, or more than the charts to a placement"
# Argo CD does nothing for an Application whose own destination its project does not allow, and says so in its status only.
for app in platform/apps/*.yaml; do
  project="$(sed -n 's/^  project: //p' "$app")"
  [ "$project" = default ] ||
    jq -e --arg project "$project" --arg to "$(sed -n '/^  destination:/,/^  [a-z]*:$/s/^    namespace: //p' "$app" | head -1)" \
      'map(select(.kind == "AppProject" and .metadata.name == $project))[0].spec.destinations | any(.namespace == $to)' <<<"$rights" >/dev/null ||
    fail "$app has a destination that its project $project does not allow"
done

# What agents requested is of one kind per directory, and nothing else is beside it.
for requests in a2p-groups/Group a2p-caches/Application a2p-redis/Application a2p-postgresql/Application a2p-mysql/Application a2p-rabbitmq/Application a2p-kafka/Application \
  a2p-attachments/Application; do
  while read -r file; do
    [ "$file" = "platform/${requests%/*}/README.md" ] || [ "$(jq -r .kind "$file" 2>/dev/null)" = "${requests#*/}" ] ||
      fail "$file is not a ${requests#*/} of an agent"
  done < <(find "platform/${requests%/*}" -type f)
  app="platform/apps/${requests%/*}.yaml"
  for setting in 'prune: true' 'selfHeal: true' 'allowEmpty: true' 'refresh: true' 'limit: 20'; do
    grep -qE "^ +$setting\$" "$app" || fail "$app lacks '$setting'"
  done
  # A file with something else would be installed with every right.
  if [ "${requests#*/}" = Application ]; then project=a2p-requests; else project=a2p-groups; fi
  grep -qx "  project: $project" "$app" || fail "$app is not in the project $project"
done
# Each placement has one Application, for one directory, and is known to the policy of the Applications.
for app in platform/apps/a2p-placement-*.yaml; do
  placement="$(basename "$app" .yaml)" && placement="${placement#a2p-placement-}"
  module=argocd
  [ ! -e "platform/apps/placement-$placement.yaml" ] || module="$(sed -n 's,^    path: platform/placement-,crossplane-,p' "platform/apps/placement-$placement.yaml")" # scripts/placement.sh wrote both
  [ "$(sed "s/a2p-placement-$placement\>/a2p-placement-local/; s/placement $placement,/placement local,/; s,capacity/$module/$placement\>,capacity/argocd/local," "$app")" = "$(cat platform/apps/a2p-placement-local.yaml)" ] ||
    fail "$app differs from that of the placement local in more than the name"
  grep -qx '  project: a2p-requests' "$app" && [ -f "capacity/$module/$placement/README.md" ] || fail "$app is not in the project a2p-requests, or its directory has no README.md"
  while read -r file; do
    [ "$(jq -r .kind "$file" 2>/dev/null)" = Application ] || fail "$file is not an Application of an agent"
  done < <(find "capacity/$module/$placement" -type f -not -name README.md)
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
    $p.automountServiceAccountToken == false and $p.shareProcessNamespace and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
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
# A chart that is listed needs its image, as long as it is, though the one of today has another.
former="$(mktemp -d "$tmp/former.XXXX")"
mkdir "$former/scripts" "$former/platform"
cp scripts/platform.sh "$former/scripts/"
cp -R platform/{root.yaml,argocd,crossplane,a2p,redis,attach-image} "$former/platform/"
sed -i 's,^image: .*,image: example.com/redis:former,' "$former/platform/redis/values.yaml"
git -C "$former" init --quiet
git -C "$former" add platform
git -C "$former" -c user.name=test -c user.email=test@example.com commit --quiet --no-verify -m former
cp platform/redis/values.yaml "$former/platform/redis/"
sed -i -E "s/\b[0-9a-f]{40}\b/$(git -C "$former" rev-parse HEAD)/" "$former/platform/a2p/applications.yaml"
[ "$("$former/scripts/platform.sh" images | grep 'redis:' | paste -sd ' ')" = "example.com/redis:former $argocd_redis" ] || fail "the image of a chart that is still listed is not loaded"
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
# A postgresql, with each plan: the memory is the limit of the pod, a quarter of it the shared buffers.
# Its image is pinned on its own, so that a bump of a2p's database does not move the data of the agents.
pg_image="$(awk '$1 == "image:" {print $2}' platform/postgresql/values.yaml)"
grep -qxE 'postgres:[0-9]+\.[0-9]+-alpine' <<<"$pg_image" || fail "the image of platform/postgresql/values.yaml is not postgres:MAJOR.MINOR-alpine"
[ "$(grep -cxF "$pg_image" <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list the image of a postgresql once"
for plan in "small 256 1024 30 64" "medium 1024 4096 100 256"; do
  read -r plan memory storage connections buffers <<<"$plan"
  postgresql="$(helm template a2p-pg-demo platform/postgresql --set "name=demo,owner=alice,plan=$plan,memoryMiB=$memory,storageMiB=$storage,maxConnections=$connections")" ||
    fail "platform/postgresql does not render"
  [ "$(grep -c '^  name: a2p-pg-demo$' <<<"$postgresql")/$(grep -c '^  namespace: a2p-pg-demo$' <<<"$postgresql")" = 1/2 ] ||
    fail "a postgresql is not all in the namespace a2p-pg-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$postgresql" || fail "the namespace of a postgresql does not name its owner"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg image "$pg_image" --arg limit "${memory}Mi" --arg storage "${storage}Mi" --arg buffers "shared_buffers=${buffers}MB" \
    --arg connections "max_connections=$((connections + 3))" --rawfile start platform/postgresql/files/start.sh '
    map(select(.kind == "StatefulSet"))[0] as $s | $s.spec.template.spec as $p | $p.containers[0] as $c |
    (map(.kind) | sort) == ["Namespace", "Service", "StatefulSet"] and
    # The rights of the jobs of the attachments name the pod postgresql-0 and its container.
    $s.metadata.name == "postgresql" and $s.spec.replicas == 1 and $s.spec.serviceName == "postgresql" and
    $p.automountServiceAccountToken == false and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 70, runAsGroup: 70, fsGroup: 70, seccompProfile: {type: "RuntimeDefault"}} and
    $c.name == "postgresql" and $c.image == $image and $c.imagePullPolicy == "IfNotPresent" and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.command[:2] == ["sh", "-c"] and $c.command[2] == $start and
    $c.command[3:] == ["start.sh", "/var/lib/postgresql/data", "postgres", "-D", "/var/lib/postgresql/data",
      "-c", "listen_addresses=*", "-c", $buffers, "-c", $connections, "-c", "lc_messages=C"] and
    # No password in the environment, and no other port than that of the Service.
    ($c | has("args") | not) and (($c.env // []) | length) == 0 and (($c.envFrom // []) | length) == 0 and $c.ports == [{containerPort: 5432}] and
    # It asks whether PostgreSQL accepts connections, as nobody: no probe has a password.
    $c.readinessProbe == {exec: {command: ["pg_isready", "--quiet", "--host", "127.0.0.1", "--username", "probe"]}, timeoutSeconds: 5} and ($c | has("livenessProbe") | not) and
    $c.resources == {requests: {cpu: "10m", memory: $limit}, limits: {memory: $limit}} and
    $c.volumeMounts == [{name: "data", mountPath: "/var/lib/postgresql"}, {name: "socket", mountPath: "/var/run/postgresql"}] and
    $p.volumes == [{name: "socket", emptyDir: {medium: "Memory", sizeLimit: "1Mi"}}] and
    ($s.spec.volumeClaimTemplates | map([.metadata.name, .spec.accessModes, .spec.resources])) ==
      [["data", ["ReadWriteOnce"], {requests: {storage: $storage}}]] and
    (map(select(.kind == "Service"))[0] | .metadata.name == "postgresql" and
      (.spec | .ports == [{port: 5432}] and (has("type") | not) and .selector == $s.spec.selector.matchLabels))
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$postgresql" | jq -s .)" >/dev/null ||
    fail "a postgresql of the plan $plan does not run as platform/postgresql promises: one pod postgresql-0, no rights, a volume, the settings of the plan, port 5432"
done
pg_values=name=demo,owner=alice,memoryMiB=256,storageMiB=1024,maxConnections=30
for missing in name owner memoryMiB storageMiB maxConnections; do
  if helm template a2p-pg-demo platform/postgresql --set "$(tr , '\n' <<<"$pg_values" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then
    fail "a postgresql renders without $missing"
  fi
done

# The start of a postgresql, with stand-ins for initdb, pg_ctl and psql: $P/superuser is what initdb reads.
P="$tmp/postgresql"
mkdir -p "$P/bin" "$P/volume"
cat >"$P/bin/initdb" <<'SH'
#!/bin/sh
echo "initdb $*" >>"$P/calls"
for argument in "$@"; do
  case "$argument" in --pgdata=*) mkdir "${argument#--pgdata=}" && echo 18 >"${argument#--pgdata=}/PG_VERSION" ;; esac
done
cat >"$P/superuser"
SH
printf '#!/bin/sh\necho "pg_ctl $*" >>"$P/calls"\n' >"$P/bin/pg_ctl"
printf '#!/bin/sh\necho "psql $*" >>"$P/calls"\ncat >"$P/sql"\n[ ! -e "$P/fail-psql" ]\n' >"$P/bin/psql"
chmod +x "$P/bin/"*
export P
# pg_start: runs it. What it calls is in $P/calls, what it prints in $P/out.
pg_start() {
  : >"$P/calls"
  PATH="$P/bin:$PATH" sh platform/postgresql/files/start.sh "$P/volume/data" echo started >"$P/out" 2>&1
}
# hba: who may connect is what the start writes, and nothing else.
hba() {
  [ "$(cat "$P/volume/data/pg_hba.conf")" = "$(printf '%s\n' "local all postgres peer" "host all postgres all reject" "host all all all scram-sha-256")" ] ||
    fail "$1, a postgresql lets in more than the superuser through its socket and the others with a password: $(cat "$P/volume/data/pg_hba.conf")"
}
pg_start || fail "the first start of a postgresql failed: $(cat "$P/out")"
[ "$(cat "$P/out")" = started ] || fail "the start of a postgresql prints more than what it runs: a log has it"
grep -qxE '[0-9a-f]{64}' "$P/superuser" || fail "the superuser's password is not 32 random bytes in hexadecimal, on the standard input of initdb"
if grep -rqFf "$P/superuser" "$P/calls" "$P/out" "$P/volume"; then fail "the superuser's password of a postgresql is in an argument, in a log or on the volume"; fi
[ "$(cat "$P/calls")" = "$(printf '%s\n' \
  "initdb --pgdata=$P/volume/data.new --username=postgres --pwfile=/dev/stdin --auth-local=peer --auth-host=scram-sha-256 --encoding=UTF8 --locale-provider=builtin --locale=C.UTF-8" \
  "pg_ctl --pgdata=$P/volume/data.new --options=-c listen_addresses='' --wait --silent start" \
  "psql --quiet --no-psqlrc --set=ON_ERROR_STOP=1 --username=postgres --dbname=postgres" \
  "pg_ctl --pgdata=$P/volume/data.new --mode=fast --wait --silent stop")" ] ||
  fail "the first start of a postgresql does not prepare it on its socket only, with a superuser that needs its password from the network: $(cat "$P/calls")"
[ "$(cat "$P/sql")" = "$(printf '%s\n' "CREATE ROLE app_owner NOLOGIN;" "CREATE DATABASE app;" "REVOKE ALL ON DATABASE app, postgres, template1 FROM PUBLIC;" \
  "GRANT CONNECT, CREATE, TEMPORARY ON DATABASE app TO app_owner;" "\\connect app" "ALTER SCHEMA public OWNER TO app_owner;")" ] ||
  fail "a postgresql does not get the database app, with a role that cannot log in and does not own it, or leaves a right to PUBLIC"
[ -e "$P/volume/data/PG_VERSION" ] && [ ! -e "$P/volume/data.new" ] || fail "the first start of a postgresql does not leave its data where the next one looks"
hba "after its first start"
# Again, as after a pod was replaced: the data is kept, and who may connect is written again.
echo "host all all all trust" >>"$P/volume/data/pg_hba.conf"
touch "$P/volume/data/kept"
pg_start && [ "$(cat "$P/out")" = started ] || fail "the second start of a postgresql failed: $(cat "$P/out")"
[ ! -s "$P/calls" ] && [ -e "$P/volume/data/kept" ] || fail "the second start of a postgresql makes its data again"
hba "after its second start"
# A first start that stopped half-way served nobody: what it left is not taken for the data.
rm -rf "$P/volume/data"
mkdir "$P/volume/data.new"
touch "$P/volume/data.new/left"
touch "$P/fail-psql"
if pg_start || grep -q started "$P/out" || [ -e "$P/volume/data" ]; then fail "a postgresql starts although its database could not be made"; fi
rm "$P/fail-psql"
pg_start || fail "the start of a postgresql after one that stopped half-way failed: $(cat "$P/out")"
[ -e "$P/volume/data/PG_VERSION" ] && [ ! -e "$P/volume/data/left" ] || fail "a postgresql takes what a first start left half-way for its data"

# A rabbitmq, with each plan: the memory is the limit of the pod, and what the broker takes 40 percent of.
# Its image is pinned whole: a job of an attachment logs in with the client that it has.
rmq_image="$(awk '$1 == "image:" {print $2}' platform/rabbitmq/values.yaml)"
grep -qxE 'rabbitmq:[0-9]+\.[0-9]+\.[0-9]+-alpine' <<<"$rmq_image" || fail "the image of platform/rabbitmq/values.yaml is not rabbitmq:MAJOR.MINOR.PATCH-alpine"
[ "$(grep -cxF "$rmq_image" <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list the image of a rabbitmq once"
for plan in "small 384 1024" "medium 1024 4096"; do
  read -r plan memory storage <<<"$plan"
  rabbitmq="$(helm template a2p-rmq-demo platform/rabbitmq --set "name=demo,owner=alice,plan=$plan,memoryMiB=$memory,storageMiB=$storage")" ||
    fail "platform/rabbitmq does not render"
  [ "$(grep -c '^  name: a2p-rmq-demo$' <<<"$rabbitmq")/$(grep -c '^  namespace: a2p-rmq-demo$' <<<"$rabbitmq")" = 1/2 ] ||
    fail "a rabbitmq is not all in the namespace a2p-rmq-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$rabbitmq" || fail "the namespace of a rabbitmq does not name its owner"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg image "$rmq_image" --arg memory "$memory" --arg limit "${memory}Mi" --arg storage "${storage}Mi" \
    --rawfile start platform/rabbitmq/files/start.sh '
    map(select(.kind == "StatefulSet"))[0] as $s | $s.spec.template.spec as $p | $p.containers[0] as $c |
    (map(.kind) | sort) == ["Namespace", "Service", "StatefulSet"] and
    # The rights of the jobs of the attachments name the pod rabbitmq-0 and its container.
    $s.metadata.name == "rabbitmq" and $s.spec.replicas == 1 and $s.spec.serviceName == "rabbitmq" and
    $p.automountServiceAccountToken == false and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 100, runAsGroup: 101, fsGroup: 101, seccompProfile: {type: "RuntimeDefault"}} and
    $c.name == "rabbitmq" and $c.image == $image and $c.imagePullPolicy == "IfNotPresent" and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.command[:2] == ["sh", "-c"] and $c.command[2] == $start and
    # The memory of the plan is what the start gives the broker.
    $c.command[3:] == ["start.sh", "/etc/rabbitmq", $memory, "rabbitmq-server"] and
    # No password in the environment: a node that is named after no address of the cluster, and the
    # ports of Erlang, those of rabbitmqctl too, on the address of the pod itself.
    ($c | has("args") | not) and (($c.envFrom // []) | length) == 0 and
    $c.env == [{name: "RABBITMQ_NODENAME", value: "rabbit@localhost"}, {name: "ERL_EPMD_ADDRESS", value: "127.0.0.1"},
      {name: "RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS", value: "-kernel inet_dist_use_interface {127,0,0,1}"},
      {name: "RABBITMQ_CTL_ERL_ARGS", value: "-kernel inet_dist_use_interface {127,0,0,1}"}] and
    # No other port than that of the Service, which the probe opens without a word: no probe has a password.
    $c.ports == [{containerPort: 5672}] and
    $c.readinessProbe == {tcpSocket: {port: 5672}, timeoutSeconds: 5} and ($c | has("livenessProbe") | not) and
    $c.resources == {requests: {cpu: "10m", memory: $limit}, limits: {memory: $limit}} and
    # The home directory, where the cookie is, is the volume; the configuration is made again at each start.
    $c.volumeMounts == [{name: "data", mountPath: "/var/lib/rabbitmq"}, {name: "configuration", mountPath: "/etc/rabbitmq"}] and
    $p.volumes == [{name: "configuration", emptyDir: {medium: "Memory", sizeLimit: "1Mi"}}] and
    ($s.spec.volumeClaimTemplates | map([.metadata.name, .spec.accessModes, .spec.resources])) ==
      [["data", ["ReadWriteOnce"], {requests: {storage: $storage}}]] and
    (map(select(.kind == "Service"))[0] | .metadata.name == "rabbitmq" and
      (.spec | .ports == [{port: 5672}] and (has("type") | not) and .selector == $s.spec.selector.matchLabels))
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$rabbitmq" | jq -s .)" >/dev/null ||
    fail "a rabbitmq of the plan $plan does not run as platform/rabbitmq promises: one pod rabbitmq-0, no rights, a volume, the memory of the plan, port 5672 alone"
done
rmq_values=name=demo,owner=alice,memoryMiB=384,storageMiB=1024
for missing in name owner memoryMiB storageMiB; do
  if helm template a2p-rmq-demo platform/rabbitmq --set "$(tr , '\n' <<<"$rmq_values" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then
    fail "a rabbitmq renders without $missing"
  fi
done

# The start of a rabbitmq. Its home directory is the volume, and $R/configuration what the broker reads.
R="$tmp/rabbitmq"
mkdir -p "$R/volume" "$R/configuration" "$R/bin"
# rmq_start MEMORY: runs it. What it prints is in $R/out.
rmq_start() { HOME="$R/volume" sh platform/rabbitmq/files/start.sh "$R/configuration" "$1" echo started >"$R/out" 2>&1; }
# rmq_settings MEMORY: the broker has the virtual host / and no user, so no guest; one that is ever made comes
# from the pod only, and nobody logs in without a name; no plugin, so no management interface and no metrics;
# 40 percent of the memory of the plan.
rmq_settings() {
  [ "$(cat "$R/configuration/rabbitmq.conf")" = "$(printf '%s\n' "listeners.tcp.default = 5672" "handshake_timeout = 10000" "loopback_users.guest = true" "anonymous_login_user = none" \
    "definitions.import_backend = local_filesystem" "definitions.local.path = $R/configuration/definitions.json" \
    "vm_memory_high_watermark.relative = 0.4" "total_memory_available_override_value = ${1}MiB" "log.console = true" "log.file = false")" ] &&
    jq -e '. == {vhosts: [{name: "/"}]}' "$R/configuration/definitions.json" >/dev/null && [ "$(cat "$R/configuration/enabled_plugins")" = "[]." ] ||
    fail "a rabbitmq of $1 MiB does not start with the virtual host / alone, no user, no plugin, and a watermark of 40 percent of its memory: $(cat "$R/configuration/rabbitmq.conf")"
}
rmq_start 384 || fail "the first start of a rabbitmq failed: $(cat "$R/out")"
[ "$(cat "$R/out")" = started ] || fail "the start of a rabbitmq prints more than what it runs: a log has it"
rmq_settings 384
cookie="$(cat "$R/volume/.erlang.cookie")"
grep -qxE '[0-9a-f]{64}' <<<"$cookie" && [ "$(stat -c %a "$R/volume/.erlang.cookie")" = 400 ] ||
  fail "the first start of a rabbitmq does not make a cookie of 32 random bytes that only its user reads"
if grep -rqF -- "$cookie" "$R/out" "$R/configuration"; then fail "the cookie of a rabbitmq is in a log or beside the volume"; fi
[ "$(find "$R/volume" -type f | wc -l)" = 1 ] || fail "the start of a rabbitmq leaves more than the cookie on the volume"
# Again, as after a pod was replaced, with another plan: the cookie is kept, and the settings are written again.
rm -f "$R/configuration"/*
rmq_start 1024 && [ "$(cat "$R/out")" = started ] || fail "the second start of a rabbitmq failed: $(cat "$R/out")"
[ "$(cat "$R/volume/.erlang.cookie")" = "$cookie" ] || fail "the second start of a rabbitmq makes another cookie"
rmq_settings 1024
# No random bytes: no cookie that anyone could guess, and no broker.
rm -f "$R/volume/.erlang.cookie"
printf '#!/bin/sh\n' >"$R/bin/od"
chmod +x "$R/bin/od"
if PATH="$R/bin:$PATH" rmq_start 384 || grep -q started "$R/out" || [ -e "$R/volume/.erlang.cookie" ]; then
  fail "a rabbitmq starts although its cookie could not be made"
fi

# A kafka, with each plan: the memory is the limit of the pod, and half of it the heap of the broker.
# Its tools administer it and log in for the jobs of the attachments, so its image is the one with them.
kafka_image="$(awk '$1 == "image:" {print $2}' platform/kafka/values.yaml)"
grep -qxE 'apache/kafka:[0-9]+\.[0-9]+\.[0-9]+' <<<"$kafka_image" || fail "the image of platform/kafka/values.yaml is not apache/kafka:MAJOR.MINOR.PATCH"
[ "$(grep -cxF "$kafka_image" <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list the image of a kafka once"
for plan in "small 768 2048" "medium 2048 8192"; do
  read -r plan memory storage <<<"$plan"
  kafka="$(helm template a2p-kafka-demo platform/kafka --set "name=demo,owner=alice,plan=$plan,memoryMiB=$memory,storageMiB=$storage")" ||
    fail "platform/kafka does not render"
  [ "$(grep -c '^  name: a2p-kafka-demo$' <<<"$kafka")/$(grep -c '^  namespace: a2p-kafka-demo$' <<<"$kafka")" = 1/2 ] ||
    fail "a kafka is not all in the namespace a2p-kafka-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$kafka" || fail "the namespace of a kafka does not name its owner"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg image "$kafka_image" --arg memory "$memory" --arg limit "${memory}Mi" --arg storage "${storage}Mi" \
    --rawfile start platform/kafka/files/start.sh '
    map(select(.kind == "StatefulSet"))[0] as $s | $s.spec.template.spec as $p | $p.containers[0] as $c |
    (map(.kind) | sort) == ["Namespace", "Service", "StatefulSet"] and
    # The rights of the jobs of the attachments name the pod kafka-0 and its container.
    $s.metadata.name == "kafka" and $s.spec.replicas == 1 and $s.spec.serviceName == "kafka" and
    $p.automountServiceAccountToken == false and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 1000, runAsGroup: 1000, fsGroup: 1000, seccompProfile: {type: "RuntimeDefault"}} and
    $c.name == "kafka" and $c.image == $image and $c.imagePullPolicy == "IfNotPresent" and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.command[:2] == ["sh", "-c"] and $c.command[2] == $start and
    # The clients are sent to the name of the Service, whatever they asked first.
    $c.command[3:] == ["start.sh", "/tmp", "/var/lib/kafka/data/log", $memory, "kafka.a2p-kafka-demo.svc", "kafka-server-start.sh"] and
    # No password in the environment, and no other port than that of the Service.
    ($c | has("args") | not) and (($c.env // []) | length) == 0 and (($c.envFrom // []) | length) == 0 and $c.ports == [{containerPort: 9092}] and
    # It opens the port only: a probe that spoke Kafka would need a password.
    $c.readinessProbe == {tcpSocket: {port: 9092}, timeoutSeconds: 5} and ($c | has("livenessProbe") | not) and
    $c.resources == {requests: {cpu: "10m", memory: $limit}, limits: {memory: $limit}} and
    # The image declares this directory as a volume: a claim mounted above it would stay empty.
    $c.volumeMounts == [{name: "data", mountPath: "/var/lib/kafka/data"}, {name: "memory", mountPath: "/tmp"}] and
    $p.volumes == [{name: "memory", emptyDir: {medium: "Memory", sizeLimit: "16Mi"}}] and
    ($s.spec.volumeClaimTemplates | map([.metadata.name, .spec.accessModes, .spec.resources])) ==
      [["data", ["ReadWriteOnce"], {requests: {storage: $storage}}]] and
    (map(select(.kind == "Service"))[0] | .metadata.name == "kafka" and
      (.spec | .ports == [{port: 9092}] and (has("type") | not) and .selector == $s.spec.selector.matchLabels))
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$kafka" | jq -s .)" >/dev/null ||
    fail "a kafka of the plan $plan does not run as platform/kafka promises: one pod kafka-0, no rights, a volume, the memory of the plan, port 9092 alone"
done
kafka_values=name=demo,owner=alice,memoryMiB=768,storageMiB=2048
for missing in name owner memoryMiB storageMiB; do
  if helm template a2p-kafka-demo platform/kafka --set "$(tr , '\n' <<<"$kafka_values" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then
    fail "a kafka renders without $missing"
  fi
done

# The start of a kafka, with stand-ins for the tool that makes its data and for the broker. $K/calls has what they
# are called with and the environment that decides their heap, their ports and their files.
K="$tmp/kafka"
mkdir -p "$K/volume" "$K/memory" "$K/bin"
cat >"$K/bin/kafka-storage.sh" <<'SH'
#!/bin/sh
echo "format $* heap=$KAFKA_HEAP_OPTS jmx=[$KAFKA_JMX_OPTS]" >>"$K/calls"
echo "Formatting metadata directory"
[ ! -e "$K/fail-format" ] || exit 1
mkdir "$K/volume/log" && touch "$K/volume/log/meta.properties"
SH
cat >"$K/bin/kafka-server-start.sh" <<'SH'
#!/bin/sh
echo "broker $* heap=$KAFKA_HEAP_OPTS jmx=[$KAFKA_JMX_OPTS] log=$KAFKA_LOG4J_OPTS directory=$LOG_DIR extra=$EXTRA_ARGS options=$KAFKA_OPTS" >>"$K/calls"
echo started
SH
chmod +x "$K/bin/"*
export K
# kafka_start MEMORY: runs it. What it prints is in $K/out.
kafka_start() {
  : >"$K/calls"
  PATH="$K/bin:$PATH" sh platform/kafka/files/start.sh "$K/memory" "$K/volume/log" "$1" kafka.a2p-kafka-demo.svc kafka-server-start.sh >"$K/out" 2>&1
}
# kafka_settings MEMORY: nobody without a password on the listener of the Service; the two others, the controller's
# included, on the address of the pod itself, and only there the administrator; nothing allowed without a rule; no
# topic made by a message; one copy of everything; segments of 64 MiB for seven days; a connection of a former
# credential gone within a minute.
kafka_settings() {
  [ "$(cat "$K/memory/server.properties")" = "$(printf '%s\n' "process.roles=broker,controller" "node.id=1" "controller.quorum.voters=1@127.0.0.1:9093" \
    "listeners=SERVICE://:9092,LOCAL://127.0.0.1:9091,CONTROLLER://127.0.0.1:9093" \
    "advertised.listeners=SERVICE://kafka.a2p-kafka-demo.svc:9092,LOCAL://127.0.0.1:9091" \
    "listener.security.protocol.map=SERVICE:SASL_PLAINTEXT,LOCAL:PLAINTEXT,CONTROLLER:PLAINTEXT" \
    "controller.listener.names=CONTROLLER" "inter.broker.listener.name=LOCAL" "sasl.enabled.mechanisms=SCRAM-SHA-512" \
    "listener.name.service.scram-sha-512.sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required;" \
    "connections.max.reauth.ms=30000" "connections.max.idle.ms=30000" \
    "authorizer.class.name=org.apache.kafka.metadata.authorizer.StandardAuthorizer" "allow.everyone.if.no.acl.found=false" "super.users=User:ANONYMOUS" \
    "log.dirs=$K/volume/log" "log.segment.bytes=67108864" "log.retention.hours=168" "auto.create.topics.enable=false" \
    "offsets.topic.replication.factor=1" "transaction.state.log.replication.factor=1" "transaction.state.log.min.isr=1" \
    "share.coordinator.state.topic.replication.factor=1" "share.coordinator.state.topic.min.isr=1")" ] ||
    fail "a kafka does not start with the settings of platform/kafka: $(cat "$K/memory/server.properties")"
  # A blank for JMX: Kafka opens a port on every address when it is empty. Nothing is written beside the program.
  [ "$(tail -1 "$K/calls")" = "broker $K/memory/server.properties heap=-Xms$(($1 / 2))m -Xmx$(($1 / 2))m jmx=[ ] log=-Dlog4j2.configurationFile=$K/memory/log4j2.properties directory=$K/memory extra=-name kafkaServer options=-XX:+ExitOnOutOfMemoryError" ] ||
    fail "a kafka of $1 MiB does not run with half of it as its heap, no port for JMX, its log on its output, and an end when its memory does: $(cat "$K/calls")"
  if grep -E 'type=(File|Rolling)' "$K/memory/log4j2.properties"; then fail "a kafka writes its log into a file"; fi
}
kafka_start 768 || fail "the first start of a kafka failed: $(cat "$K/out")"
[ "$(cat "$K/out")" = started ] || fail "the start of a kafka prints more than what it runs: $(cat "$K/out")"
kafka_settings 768
grep -qxE "format format --cluster-id [A-Za-z0-9]{22} --config $K/memory/server.properties heap=-Xmx128m jmx=\[ \]" "$K/calls" ||
  fail "the first start of a kafka does not make its data with an identifier of its own: $(cat "$K/calls")"
# Again, as after a pod was replaced: the data stays, and what a killed container left in memory goes.
touch "$K/memory/libzstd-left.so"
kafka_start 2048 && [ "$(cat "$K/out")" = started ] || fail "the second start of a kafka failed: $(cat "$K/out")"
kafka_settings 2048
if grep -q '^format' "$K/calls"; then fail "the second start of a kafka makes its data again"; fi
[ ! -e "$K/memory/libzstd-left.so" ] || fail "what a killed kafka left in the memory of its pod stays there"
# Data that could not be made: no broker, and the log says why.
rm -r "$K/volume/log"
touch "$K/fail-format"
if kafka_start 768 || grep -q '^broker' "$K/calls"; then fail "a kafka starts although its data could not be made"; fi
grep -q "Formatting metadata directory" "$K/out" || fail "the log of a kafka does not say why its data could not be made"

# A mysql, with each plan: the memory is the limit of the pod, a quarter of it the InnoDB buffer pool, and the
# connections are those of the plan, as MySQL lets its administrator in once more. Its image is pinned on its own.
mysql_image="$(awk '$1 == "image:" {print $2}' platform/mysql/values.yaml)"
grep -qxE 'public\.ecr\.aws/docker/library/mysql:[0-9]+\.[0-9]+\.[0-9]+' <<<"$mysql_image" ||
  fail "the image of platform/mysql/values.yaml is not public.ecr.aws/docker/library/mysql:MAJOR.MINOR.PATCH"
[ "$(grep -cxF "$mysql_image" <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list the image of a mysql once"
for plan in "small 512 2048 30 128 16 64" "medium 1536 8192 100 384 48 192"; do
  read -r plan memory storage connections pool log temporary <<<"$plan"
  mysql="$(helm template a2p-mysql-demo platform/mysql --set "name=demo,owner=alice,plan=$plan,memoryMiB=$memory,storageMiB=$storage,maxConnections=$connections")" ||
    fail "platform/mysql does not render"
  [ "$(grep -c '^  name: a2p-mysql-demo$' <<<"$mysql")/$(grep -c '^  namespace: a2p-mysql-demo$' <<<"$mysql")" = 1/2 ] ||
    fail "a mysql is not all in the namespace a2p-mysql-NAME"
  grep -q '^    a2p.chussenot.github.io/owner: "alice"$' <<<"$mysql" || fail "the namespace of a mysql does not name its owner"
  # What it runs, compared whole: a line that disappears here is a safeguard or a promise lost.
  jq -e --arg image "$mysql_image" --arg limit "${memory}Mi" --arg storage "${storage}Mi" --arg pool "--innodb-buffer-pool-size=${pool}M" \
    --arg log "--innodb-log-buffer-size=${log}M" --arg temporary "--temptable-max-ram=${temporary}M" \
    --arg connections "--max-connections=$connections" --rawfile start platform/mysql/files/start.sh '
    map(select(.kind == "StatefulSet"))[0] as $s | $s.spec.template.spec as $p | $p.containers[0] as $c |
    (map(.kind) | sort) == ["Namespace", "Service", "StatefulSet"] and
    # The rights of the jobs of the attachments name the pod mysql-0 and its container.
    $s.metadata.name == "mysql" and $s.spec.replicas == 1 and $s.spec.serviceName == "mysql" and
    $p.automountServiceAccountToken == false and ($p.containers | length) == 1 and (($p.initContainers // []) | length) == 0 and
    $p.securityContext == {runAsNonRoot: true, runAsUser: 999, runAsGroup: 999, fsGroup: 999, seccompProfile: {type: "RuntimeDefault"}} and
    $c.name == "mysql" and $c.image == $image and $c.imagePullPolicy == "IfNotPresent" and
    $c.securityContext == {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}} and
    $c.command[:2] == ["sh", "-c"] and $c.command[2] == $start and
    # No performance schema, no binary log, and no port 33060.
    $c.command[3:] == ["start.sh", "/var/lib/mysql/data", "mysqld", "--datadir=/var/lib/mysql/data", "--tmpdir=/var/lib/mysql",
      $pool, $log, $temporary, $connections, "--performance-schema=OFF", "--disable-log-bin", "--password-require-current=ON", "--mysqlx=OFF"] and
    # No password in the environment, and no other port than that of the Service.
    ($c | has("args") | not) and (($c.env // []) | length) == 0 and (($c.envFrom // []) | length) == 0 and $c.ports == [{containerPort: 3306}] and
    # It asks whether MySQL greets on its network port, as nobody: no probe has a password.
    $c.readinessProbe == {exec: {command: ["mysqladmin", "--host=127.0.0.1", "--protocol=tcp", "--user=probe", "--connect-timeout=3", "ping"]},
      timeoutSeconds: 5} and ($c | has("livenessProbe") | not) and
    $c.resources == {requests: {cpu: "10m", memory: $limit}, limits: {memory: $limit}} and
    $c.volumeMounts == [{name: "data", mountPath: "/var/lib/mysql"}, {name: "socket", mountPath: "/var/run/mysqld"}] and
    $p.volumes == [{name: "socket", emptyDir: {medium: "Memory", sizeLimit: "1Mi"}}] and
    ($s.spec.volumeClaimTemplates | map([.metadata.name, .spec.accessModes, .spec.resources])) ==
      [["data", ["ReadWriteOnce"], {requests: {storage: $storage}}]] and
    (map(select(.kind == "Service"))[0] | .metadata.name == "mysql" and
      (.spec | .ports == [{port: 3306}] and (has("type") | not) and .selector == $s.spec.selector.matchLabels))
  ' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$mysql" | jq -s .)" >/dev/null ||
    fail "a mysql of the plan $plan does not run as platform/mysql promises: one pod mysql-0, no rights, a volume, the settings of the plan, port 3306"
done
mysql_values=name=demo,owner=alice,memoryMiB=512,storageMiB=2048,maxConnections=30
for missing in name owner memoryMiB storageMiB maxConnections; do
  if helm template a2p-mysql-demo platform/mysql --set "$(tr , '\n' <<<"$mysql_values" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then
    fail "a mysql renders without $missing"
  fi
done

# The start of a mysql, with a stand-in for mysqld: $M/sql is what it reads when it makes the data.
M="$tmp/mysql"
mkdir -p "$M/bin" "$M/volume"
cat >"$M/bin/mysqld" <<'SH'
#!/bin/sh
echo "mysqld $*" >>"$M/calls"
cat >"$M/sql"
for argument in "$@"; do
  case "$argument" in --datadir=*) mkdir -p "${argument#--datadir=}" && touch "${argument#--datadir=}/ibdata1" ;; esac
done
# As mysqld does, it says on its standard error what it made, or why it could not.
[ ! -e "$M/fail-mysqld" ] || { echo "the data directory is unusable" >&2; exit 1; }
for argument in "$@"; do
  case "$argument" in --datadir=*) touch "${argument#--datadir=}/mysql.ibd" ;; esac
done
echo "root@localhost is created with an empty password" >&2
SH
chmod +x "$M/bin/mysqld"
export M
# mysql_start: runs it. What it calls is in $M/calls, what it prints in $M/out.
mysql_start() {
  : >"$M/calls"
  PATH="$M/bin:$PATH" sh platform/mysql/files/start.sh "$M/volume/data" echo started >"$M/out" 2>&1
}
mysql_start || fail "the first start of a mysql failed: $(cat "$M/out")"
[ "$(cat "$M/out")" = started ] || fail "the start of a mysql prints more than what it runs: a log has it"
# Without the network, with the administrator that MySQL makes for its socket, and nothing in the file system of the container.
[ "$(cat "$M/calls")" = "mysqld --initialize-insecure --datadir=$M/volume/data.new --tmpdir=$M/volume --init-file=/dev/stdin" ] ||
  fail "the first start of a mysql does not make its data beside where it will be, without listening: $(cat "$M/calls")"
[ "$(cat "$M/sql")" = "CREATE DATABASE app;" ] || fail "a mysql does not get the database app, or gets more: $(cat "$M/sql")"
[ -e "$M/volume/data/mysql.ibd" ] && [ ! -e "$M/volume/data.new" ] || fail "the first start of a mysql does not leave its data where the next one looks"
# Again, as after a pod was replaced: the data is kept.
touch "$M/volume/data/kept"
mysql_start && [ "$(cat "$M/out")" = started ] || fail "the second start of a mysql failed: $(cat "$M/out")"
[ ! -s "$M/calls" ] && [ -e "$M/volume/data/kept" ] || fail "the second start of a mysql makes its data again"
# A first start that stopped half-way served nobody: what it left is not taken for the data, and the log says why.
rm -rf "$M/volume/data"
mkdir "$M/volume/data.new"
touch "$M/volume/data.new/left" "$M/fail-mysqld"
if mysql_start || grep -q started "$M/out" || [ -e "$M/volume/data" ]; then fail "a mysql starts although its data could not be made"; fi
[ "$(cat "$M/out")" = "the data directory is unusable" ] || fail "the log of a mysql whose data could not be made does not say why: $(cat "$M/out")"
rm "$M/fail-mysqld"
mysql_start || fail "the start of a mysql after one that stopped half-way failed: $(cat "$M/out")"
[ -e "$M/volume/data/mysql.ibd" ] && [ ! -e "$M/volume/data/left" ] || fail "a mysql takes what a first start left half-way for its data"

# An attachment, with the values that each file of platform/a2p-attachments/ gives.
values=name=demo,owner=alice,serviceKind=redis,service=orders,serviceNamespace=a2p-redis-orders,namespace=team,alias=cache,rotation=3
attachment="$(helm template a2p-att-demo platform/attachment --set "$values")" || fail "platform/attachment does not render"
# A job cannot download anything: its image is known by the versions it was built with.
attach_image="$(awk '$1 == "image:" {print $2}' platform/attachment/values.yaml)"
grep -qxE "a2p/attach:[0-9]+\.[0-9]+\.[0-9]+-kubectl-$(awk -F'"' '$1 == "kubectl = " {print $2}' mise.toml)" <<<"$attach_image" ||
  fail "the image of platform/attachment/values.yaml is not a2p/attach:ALPINE-kubectl-VERSION, with the kubectl of mise.toml, which scripts/platform.sh puts into it"
# shellcheck disable=SC2016 # the argument of the Dockerfile, not a variable of this script
grep -qx 'FROM alpine:${ALPINE_VERSION}' platform/attach-image/Dockerfile || fail "the image of the attachments' jobs is not the alpine of its tag"
[ "$(grep -c '^a2p/attach:' <<<"$images")" = 1 ] || fail "scripts/platform.sh images does not list the image of the attachments' jobs once"
# What it installs, compared whole: a line that disappears here is a safeguard or a promise lost.
jq -e --arg image "$attach_image" --rawfile job platform/attachment/files/job.sh --rawfile commands platform/attachment/files/redis.sh '
  def named($kind; $name): map(select(.kind == $kind and .metadata.name == $name))[0];
  {"a2p.chussenot.github.io/attachment": "demo", "a2p.chussenot.github.io/owner": "alice"} as $of |
  # Argo CD makes the failed job of an end again, and removes all four objects once it succeeded.
  ($of + {"argocd.argoproj.io/hook": "PostDelete", "argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation,HookSucceeded"}) as $ending |
  # By the name of the pod: no list, and no other pod of the service.
  [{apiGroups: [""], resources: ["pods"], resourceNames: ["redis-0"], verbs: ["get"]},
    {apiGroups: [""], resources: ["pods/exec"], resourceNames: ["redis-0"], verbs: ["create"]}] as $reach |
  # The job of a delivery has no name of its own, and comes first.
  (map(select(.kind == "Job")) | sort_by(.metadata.name)) as [$deliver, $end] |
  (map("\(.kind) \(.metadata.namespace) \(.metadata.name // .metadata.generateName)") | sort) == [
    "Job a2p-redis-orders a2p-att-0end-demo", "Job a2p-redis-orders a2p-att-demo-",
    "Role a2p-ns-team a2p-att-cache", "Role a2p-redis-orders a2p-att-0end-demo", "Role a2p-redis-orders a2p-att-demo",
    "RoleBinding a2p-ns-team a2p-att-cache", "RoleBinding a2p-redis-orders a2p-att-0end-demo", "RoleBinding a2p-redis-orders a2p-att-demo",
    "Secret a2p-ns-team a2p-att-cache",
    "ServiceAccount a2p-redis-orders a2p-att-0end-demo", "ServiceAccount a2p-redis-orders a2p-att-demo"] and
  # The policy of platform/a2p/attachments.yaml finds every object by these two.
  all(.[]; .metadata.annotations | contains($of)) and
  # No data in Git: the job writes it, and another rotation is the difference that runs the job.
  (named("Secret"; "a2p-att-cache") | (has("data") or has("stringData") | not) and .type == "Opaque" and
    .metadata.annotations == $of + {"a2p.chussenot.github.io/service": "redis.orders", "a2p.chussenot.github.io/rotation": "3"}) and
  named("Role"; "a2p-att-cache").rules == [{apiGroups: [""], resources: ["secrets"], resourceNames: ["a2p-att-cache"], verbs: ["get", "patch"]}] and
  named("Role"; "a2p-att-demo").rules == $reach and named("Role"; "a2p-att-0end-demo").rules == $reach and
  # The job that ends the attachment has no right on the Secret.
  (map(select(.kind == "RoleBinding") | [.metadata.namespace, .metadata.name, .roleRef, .subjects]) | sort) == ([
    ["a2p-ns-team", "a2p-att-cache", "a2p-att-demo"], ["a2p-redis-orders", "a2p-att-0end-demo", "a2p-att-0end-demo"],
    ["a2p-redis-orders", "a2p-att-demo", "a2p-att-demo"]] | map([.[0], .[1], {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: .[1]},
      [{kind: "ServiceAccount", name: .[2], namespace: "a2p-redis-orders"}]])) and
  # One name for the four objects of the end, which no object of another attachment can have; a new one for each delivery.
  all(.[] | select(.metadata.name == "a2p-att-0end-demo"); .metadata.annotations == $ending) and
  ([.[] | select(.metadata.annotations | has("argocd.argoproj.io/hook")) | .metadata.name] | sort) == [null, "a2p-att-0end-demo", "a2p-att-0end-demo", "a2p-att-0end-demo", "a2p-att-0end-demo"] and
  $deliver.metadata.annotations == $of + {"argocd.argoproj.io/hook": "PostSync", "argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation,HookSucceeded"} and
  # No retry of their own: Argo CD makes the attempts.
  all($deliver, $end; .spec | (del(.template) == {backoffLimit: 0, activeDeadlineSeconds: 120}) and (.template | has("metadata") | not) and
    (.template.spec | del(.containers, .serviceAccountName) ==
      {restartPolicy: "Never", securityContext: {runAsNonRoot: true, runAsUser: 65534, seccompProfile: {type: "RuntimeDefault"}}}) and
    (.template.spec.containers | length) == 1 and (.template.spec.containers[0] | del(.command) == {name: "attach", image: $image, imagePullPolicy: "IfNotPresent",
      resources: {requests: {cpu: "10m", memory: "64Mi"}, limits: {memory: "64Mi"}},
      securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}}}) and
    .template.spec.containers[0].command[:4] == ["sh", "-c", $job, "job.sh"]) and
  ([$deliver, $end] | map(.spec.template.spec | [.serviceAccountName, .containers[0].command[4:]])) == [
    ["a2p-att-demo", ["deliver", $commands, "redis", "demo", "a2p-redis-orders", "team", "cache", "3"]],
    ["a2p-att-0end-demo", ["end", $commands, "redis", "demo", "a2p-redis-orders"]]]
' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$attachment" | jq -s 'map(del(.metadata.annotations.test))')" >/dev/null ||
  fail "an attachment is not what platform/attachment promises: an empty Secret, rights by name, two jobs without retries and with a deadline, the one that ends it with a fixed name"
for missing in name owner serviceKind service serviceNamespace namespace alias rotation; do
  if helm template a2p-att-demo platform/attachment --set "$(tr , '\n' <<<"$values" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then
    fail "an attachment renders without $missing"
  fi
done
# A mistake in the server must not attach to something else.
if helm template a2p-att-demo platform/attachment --set "$values,serviceKind=cache" >/dev/null 2>&1; then
  fail "an attachment renders for a kind of service that the chart has no commands for"
fi
# Argo CD names the job of a delivery by 27 more characters, and Kubernetes refuses one of more than
# 63: an attachment with a long name would never be delivered. Two of them keep two names.
generated() { helm template a2p-att-demo platform/attachment --set "$values,name=$1" | awk '$1 == "generateName:" {print $2}'; }
long=abcdefghijklmnopqrstuvwxyz0123456789abcd
[ "$(generated "${long:0:27}")" = "a2p-att-${long:0:27}-" ] || fail "the job of an attachment with a name of 27 characters does not have that name"
for name in "${long:0:28}" "$long"; do
  name="$(generated "$name")"
  [ "${#name}" = 36 ] && [[ "$name" =~ ^a2p-att-[a-z0-9-]+-$ ]] || fail "the job of an attachment with a long name would have the name $name and 27 characters more"
done
[ "$(generated "$long")" != "$(generated "${long:0:39}x")" ] || fail "two attachments with long names have the same job"
[ "$(helm template a2p-att-demo platform/attachment --set "$values,name=$long" | grep -c "name: a2p-att-0end-$long\$")" = 6 ] ||
  fail "the job that ends an attachment with a long name, or one of its three objects, does not have its whole name"

# The two scripts of an attachment, with stand-ins for kubectl and redis-cli. $A/delivered and
# $A/password are what the Secret has; $A/login and $A/admin are what the redis answers to the
# attachment's user and to the administrator.
A="$tmp/attachment"
mkdir -p "$A/bin"
cat >"$A/bin/redis-cli" <<'SH'
#!/bin/sh
echo "redis-cli $*" >>"$A/calls"
asked="$(cat)"
printf '%s\n' "$asked" >>"$A/asked"
case "$asked" in
  # As Redis does, an error has the word that it refused: PASSWORD, in $A/admin.
  "AUTH a2p_admin "*) sed "s/PASSWORD/$(printf '%s\n' "$asked" | sed -n 's/.*>//p')/" "$A/admin" ;;
  # $A/login.next is what it says from the second login on.
  *)
    cat "$A/login"
    [ ! -e "$A/login.next" ] || mv -f "$A/login.next" "$A/login"
    ;;
esac
SH
cat >"$A/bin/kubectl" <<'SH'
#!/bin/sh
# The scripts are arguments of several lines: not kept.
shown=""
for argument in "$@"; do
  case "$argument" in *"
"*) argument=SCRIPT ;; esac
  shown="$shown $argument"
done
echo "kubectl$shown" >>"$A/calls"
case "$shown" in
  *" get secret "*) [ ! -e "$A/unreadable" ] || exit 1; case "$shown" in *.rotation*) cat "$A/delivered" ;; *) cat "$A/password" ;; esac ;;
  # Here, where redis-cli is the stand-in above, and psql, mysql, rabbitmqctl, erl and the tools of Kafka those below.
  *" exec -i redis-0 -c redis -- "* | *" exec -i postgresql-0 -c postgresql -- "* | *" exec -i mysql-0 -c mysql -- "* | *" exec -i rabbitmq-0 -c rabbitmq -- "* | *" exec -i kafka-0 -c kafka -- "*) while [ "$1" != -- ]; do shift; done; shift; exec "$@" ;;
  *" patch secret "*) cat >"$A/patch" ;;
esac
SH
chmod +x "$A/bin/"*
export A ADMIN="$A/administrator"
digest 7 >"$ADMIN"
# job ACTION: with the values of the chart above. What it prints is in $A/out.
job() {
  rm -f "$A/patch"
  : >"$A/calls"
  : >"$A/asked"
  PATH="$A/bin:$PATH" sh platform/attachment/files/job.sh "$1" "$(cat platform/attachment/files/redis.sh)" redis demo a2p-redis-orders team cache 3 >"$A/out" 2>&1
}
# answers LOGIN ADMIN...: what the redis says to a login of the user, and to each command of the administrator.
answers() {
  echo "$1" >"$A/login"
  shift
  printf '%s\n' "$@" >"$A/admin"
}
# secret ROTATION PASSWORD: what the Secret has, of the user att_demo; nothing, without arguments.
secret() {
  rm -f "$A/unreadable"
  echo "${1:+$1 att_demo}" >"$A/delivered"
  printf %s "${2:-}" >"$A/password"
}
# altered: the password that the administrator gave the user, if it did.
altered() { sed -n 's/^ACL SETUSER att_demo reset on ~\* &\* +@all -@admin >//p' "$A/asked"; }
# nowhere PASSWORD...: none is an argument of a command, nor printed.
nowhere() {
  local password
  for password in "$@" "$(cat "$ADMIN")"; do
    if grep -qF -- "$password" "$A/calls" "$A/out"; then fail "an attachment's job has a password in an argument or in its output: $(grep -lF -- "$password" "$A/calls" "$A/out")"; fi
  done
}
# delivered: the job gave the user a new password and wrote it, with the rest, into the Secret.
delivered() {
  local password
  password="$(altered)"
  grep -qxE '[0-9a-f]{64}' <<<"$password" || fail "$1: the password of an attachment is not 32 random bytes in hexadecimal"
  jq -e --arg password "$password" '. == {stringData: {host: "redis.a2p-redis-orders.svc", port: "6379", username: "att_demo", password: $password,
    url: "redis://att_demo:\($password)@redis.a2p-redis-orders.svc:6379", rotation: "3"}}' "$A/patch" >/dev/null ||
    fail "$1: the Secret does not get host, port, username, password, url and rotation, with the password that the service has"
  # Made and kept by the service, the former connections closed, then tried through the Service, then written.
  [ "$(grep -c . "$A/asked")" = 5 ] && [ "$(tail -4 "$A/asked")" = "$(printf '%s\n' "ACL SETUSER att_demo reset on ~* &* +@all -@admin >$password" "ACL SAVE" "CLIENT KILL USER att_demo" "AUTH att_demo $password")" ] ||
    fail "$1: the job does not alter the user, keep it with ACL SAVE, close its connections, then log in with the new password"
  grep -qx 'redis-cli -h redis.a2p-redis-orders.svc -p 6379' "$A/calls" || fail "$1: the login is not tried through the Service"
  grep -qx 'kubectl -n a2p-ns-team patch secret a2p-att-cache --type merge --patch-file /dev/stdin' "$A/calls" || fail "$1: the Secret is not written from standard input"
  nowhere "$password"
  echo "$password"
}
# untouched WHY: nothing was altered and nothing written.
untouched() {
  [ -z "$(altered)" ] && [ ! -e "$A/patch" ] && ! grep -q 'ACL' "$A/asked" || fail "$1, and the job altered the user or the Secret all the same"
}
old="$(digest 5)"

# A Secret without data: the first delivery, and after someone emptied it.
secret
answers OK OK OK OK 0
job deliver || fail "the first delivery failed: $(cat "$A/out")"
first="$(delivered "a first delivery")"
grep -q '^kubectl -n a2p-redis-orders exec -i redis-0 -c redis -- sh -c SCRIPT redis.sh alter att_demo$' "$A/calls" || fail "the job does not reach the pod redis-0 of the service"
job deliver || fail "a second delivery failed: $(cat "$A/out")"
again="$(delivered "a second delivery")" # not in the test: a delivery that fails must stop here
[ "$again" != "$first" ] || fail "two deliveries make the same password"
# Another rotation than the file's: a new password, without a question to the service.
secret 2 "$old"
answers OK OK OK OK 12
job deliver || fail "a rotation failed: $(cat "$A/out")"
delivered "a rotation" >/dev/null
# The rotation of the file, and a password that works: nothing, as after a change of the chart.
secret 3 "$old"
job deliver || fail "a synchronization at the same rotation failed: $(cat "$A/out")"
untouched "the Secret has the rotation and a password that works"
[ "$(cat "$A/asked")" = "AUTH att_demo $old" ] || fail "the job does not try the password of the Secret"
nowhere "$old"
# The same, and the service refuses the password: made again without its users, or the user dropped by hand.
answers "WRONGPASS invalid username-password pair or user is disabled." OK OK OK 0
# The second login, with the new password, is accepted.
echo OK >"$A/login.next"
job deliver || fail "a delivery after the service refused the password failed: $(cat "$A/out")"
[ "$(head -1 "$A/asked")" = "AUTH att_demo $old" ] && sed -i 1d "$A/asked" || fail "the job does not try the password of the Secret first"
again="$(delivered "a password that the service refuses")" # not in the test: a delivery that fails must stop here
[ "$again" != "$old" ] || fail "the job delivered the password that the service refuses"
nowhere "$old"
# The same, and the service does not say: no answer, or no connection left. A password that works is not replaced.
for answer in "" "ERR max number of clients reached"; do
  answers "$answer" OK OK OK 1
  if job deliver; then fail "the job succeeded although the service did not say whether the password works"; fi
  untouched "the service answered '$answer' to the login"
  grep -q 'nothing was altered$' "$A/out" || fail "the job does not say that it altered nothing: $(cat "$A/out")"
done
# A Secret that cannot be read is not one without data.
secret 3 "$old"
touch "$A/unreadable"
answers OK OK OK OK 12
if job deliver; then fail "the job succeeded although the Secret could not be read"; fi
untouched "the Secret could not be read"
# The service refuses the command that sets the password, with an error that repeats it: the log names the step, and has no password.
secret
answers OK OK "ERR Error in ACL SETUSER modifier '>PASSWORD': Syntax error" NOAUTH NOAUTH
if job deliver; then fail "the job succeeded although the service refused the new password"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that the service refused into the Secret"
grep -q "the alteration of the user att_demo failed" "$A/out" || fail "the log of the job does not say which step failed: $(cat "$A/out")"
# Its credential still works: nothing may have ended before the alteration.
[ "$(sed -n 2p "$A/asked" | cut -d' ' -f1-2)" = "ACL SETUSER" ] || fail "the job does something to the user before the alteration, which the service can refuse"
nowhere "$(altered)"
# The removal that the service did not keep would be undone by its next start.
answers OK OK OK "ERR There was an error trying to save the ACLs" 1
if job deliver; then fail "the job succeeded although the service did not keep the user"; fi
[ ! -e "$A/patch" ] && grep -q "ACL SAVE failed" "$A/out" || fail "the job delivered a user that the service did not keep"
# Connections of the former password that stay open: nothing is written, and Argo CD tries again.
answers OK OK OK OK "ERR No such user"
if job deliver; then fail "the job succeeded although the connections of the user were not closed"; fi
[ ! -e "$A/patch" ] && grep -q "the end of the connections of the user att_demo failed" "$A/out" || fail "the job delivered a password while the former one had connections"
# The new password is refused through the Service: nothing is written.
answers "WRONGPASS invalid username-password pair or user is disabled." OK OK OK 1
if job deliver; then fail "the job succeeded although the new password is refused"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that does not work into the Secret"
nowhere "$(altered)"

# The end: the user is dropped and the removal kept. One that does not exist counts as dropped.
for dropped in 1 0; do
  answers OK OK "$dropped" OK
  job end || fail "the end of an attachment failed, the service having dropped $dropped user: $(cat "$A/out")"
  [ "$(tail -2 "$A/asked")" = "$(printf '%s\n' "ACL DELUSER att_demo" "ACL SAVE")" ] || fail "the end does not drop the user att_demo and keep that"
  [ "$(cat "$A/calls")" = "$(printf '%s\n' "kubectl -n a2p-redis-orders exec -i redis-0 -c redis -- sh -c SCRIPT redis.sh drop att_demo" "redis-cli -h 127.0.0.1 -p 6379")" ] ||
    fail "the end does more than one command in the pod of the service: $(cat "$A/calls")"
  nowhere
done
for answer in "OK 1 ERR" "NOAUTH" ""; do
  # shellcheck disable=SC2086 # one reply per word
  answers OK $answer
  if job end; then fail "the end of an attachment succeeded although the service answered '$answer'"; fi
  nowhere
done
# The address that a pod of the agent uses.
[ "$(printf %s "$old" | sh platform/attachment/files/redis.sh url att_demo redis.a2p-redis-orders.svc)" = "redis://att_demo:$old@redis.a2p-redis-orders.svc:6379" ] ||
  fail "the url of a redis is not redis://USER:PASSWORD@HOST:6379"

# An attachment to a postgresql: the same objects, with rights on the pod postgresql-0 and the commands of that kind.
pg_values=name=demo,owner=alice,serviceKind=postgresql,service=orders,serviceNamespace=a2p-pg-orders,namespace=team,alias=db,rotation=3
attachment="$(helm template a2p-att-demo platform/attachment --set "$pg_values")" || fail "platform/attachment does not render for a postgresql"
jq -e --rawfile commands platform/attachment/files/postgresql.sh '
  [{apiGroups: [""], resources: ["pods"], resourceNames: ["postgresql-0"], verbs: ["get"]},
    {apiGroups: [""], resources: ["pods/exec"], resourceNames: ["postgresql-0"], verbs: ["create"]}] as $reach |
  (map(select(.kind == "Role" and .metadata.namespace == "a2p-pg-orders") | .rules)) == [$reach, $reach] and
  map(select(.kind == "Secret"))[0].metadata.annotations["a2p.chussenot.github.io/service"] == "postgresql.orders" and
  (map(select(.kind == "Job")) | sort_by(.metadata.name) | map(.spec.template.spec.containers[0].command[4:])) == [
    ["deliver", $commands, "postgresql", "demo", "a2p-pg-orders", "team", "db", "3"], ["end", $commands, "postgresql", "demo", "a2p-pg-orders"]]
' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$attachment" | jq -s .)" >/dev/null ||
  fail "an attachment to a postgresql does not reach the pod postgresql-0 alone, with the commands of platform/attachment/files/postgresql.sh"

# The two scripts for a postgresql, with the stand-in for kubectl above and one for psql. $A/login is what
# PostgreSQL answers to a login of the attachment's user, and $A/admin has a line for each call of the superuser.
cat >"$A/bin/psql" <<'SH'
#!/bin/sh
# With its environment: a password must not be there either.
echo "psql $* $(env | grep '^PG' | sort | tr '\n' ' ')" >>"$A/calls"
asked="$(cat)"
printf '%s\n' "$asked" >>"$A/asked"
case " $* " in
  *" --host="*)
    said="$(cat "$A/login")"
    # $A/login.next is what it says from the second login on.
    [ ! -e "$A/login.next" ] || mv -f "$A/login.next" "$A/login"
    [ "$said" != OK ] || { echo 1; exit 0; }
    echo "psql: error: connection to server at \"postgresql.a2p-pg-orders.svc\", port 5432 failed: $said" >&2
    exit 2
    ;;
esac
said="$(head -1 "$A/admin")"
sed -i 1d "$A/admin"
case "$said" in
  "") exit 2 ;;
  OK) ;;
  # As psql does, an error shows the line of the statement that failed.
  ERR)
    printf 'ERROR:  it failed\nLINE 1: %s\n' "$asked" >&2
    exit 3
    ;;
  *) echo "$said" ;;
esac
SH
chmod +x "$A/bin/psql"
# pg_job ACTION: with the values of the chart above. What it prints is in $A/out.
pg_job() {
  rm -f "$A/patch"
  : >"$A/calls"
  : >"$A/asked"
  PATH="$A/bin:$PATH" sh platform/attachment/files/job.sh "$1" "$(cat platform/attachment/files/postgresql.sh)" postgresql demo a2p-pg-orders team db 3 >"$A/out" 2>&1
}
# pg_altered: the password that the superuser gave the user, if it did.
pg_altered() { sed -nE "s/^(CREATE ROLE \"att_demo\" LOGIN PASSWORD '([0-9a-f]*)' IN ROLE app_owner|ALTER ROLE \"att_demo\" LOGIN PASSWORD '([0-9a-f]*)');\$/\\2\\3/p" "$A/asked" | sort -u; }
# What closes the connections of the user, and looks that none is left.
pg_closed=("SELECT pg_terminate_backend(pid, 10000) FROM pg_stat_activity WHERE usename = 'att_demo' OR usename IS NULL AND backend_type = 'client backend' \\g /dev/null"
  "SELECT count(*) FROM pg_stat_activity WHERE usename = 'att_demo';")
# pg_delivered WHAT STATEMENT...: the job gave the user a new password with these statements, tried it through
# the Service, and wrote it, with the rest, into the Secret.
pg_delivered() {
  local what="$1" password quiet="SET log_statement = 'none'; SET log_min_error_statement = 'panic'; SET log_min_duration_statement = -1;"
  shift
  password="$(pg_altered)"
  grep -qxE '[0-9a-f]{64}' <<<"$password" || fail "$what: the password of an attachment to a postgresql is not 32 random bytes in hexadecimal, the same in each statement"
  jq -e --arg password "$password" '. == {stringData: {host: "postgresql.a2p-pg-orders.svc", port: "5432", username: "att_demo", password: $password,
    database: "app", url: "postgresql://att_demo:\($password)@postgresql.a2p-pg-orders.svc:5432/app", rotation: "3"}}' "$A/patch" >/dev/null ||
    fail "$what: the Secret does not get host, port, username, password, database, url and rotation, with the password that the service has"
  # Each statement with the password comes after what keeps it and its failure out of the log of PostgreSQL;
  # then the session and the group of the user; then its connections, which outlive a password; then the login, whose standard input is the password.
  [ "$(cat "$A/asked")" = "$(for statement in "$@"; do printf '%s\n' "$quiet" "${statement//PASSWORD/PASSWORD \'$password\'}"; done
    printf '%s\n' "SET client_min_messages = warning;" 'ALTER ROLE "att_demo" SET role = app_owner;' 'GRANT app_owner TO "att_demo";' "${pg_closed[@]}" "$password")" ] ||
    fail "$what: the job does not give the password without a trace in the log of PostgreSQL, make the user a member of app_owner, close its connections, then log in: $(sed -E 's/[0-9a-f]{64}/.../g' "$A/asked")"
  grep -qx 'psql --quiet --no-psqlrc --no-align --tuples-only --host=postgresql.a2p-pg-orders.svc --port=5432 --username=att_demo --dbname=app --command=SELECT 1 PGCONNECT_TIMEOUT=10 ' "$A/calls" ||
    fail "$what: the login is not tried through the Service, in the database app"
  nowhere "$password"
  echo "$password"
}
# pg_untouched WHY: no statement of the superuser, and nothing written.
pg_untouched() {
  [ ! -e "$A/patch" ] && ! grep -qE 'ROLE|GRANT' "$A/asked" || fail "$1, and the job altered the user or the Secret all the same"
}
create='CREATE ROLE "att_demo" LOGIN PASSWORD IN ROLE app_owner;'
alter='ALTER ROLE "att_demo" LOGIN PASSWORD;'
wrong='FATAL:  password authentication failed for user "att_demo"'

# A Secret without data: the user is made.
secret
answers OK OK OK 0
pg_job deliver || fail "the first delivery to a postgresql failed: $(cat "$A/out")"
first="$(pg_delivered "a first delivery to a postgresql" "$create")"
grep -q '^kubectl -n a2p-pg-orders exec -i postgresql-0 -c postgresql -- sh -c SCRIPT postgresql.sh alter att_demo$' "$A/calls" || fail "the job does not reach the pod postgresql-0 of the service"
# Another rotation: the creation fails for a user that exists, with an error that repeats the statement, and the
# user gets the password. Neither is in the log of the job.
secret 2 "$old"
answers OK ERR OK OK 0
pg_job deliver || fail "a rotation of a postgresql failed: $(cat "$A/out")"
again="$(pg_delivered "a rotation of a postgresql" "$create" "$alter")" # not in the test: a delivery that fails must stop here
[ "$again" != "$first" ] || fail "two deliveries to a postgresql make the same password"
# The rotation of the file, and a password that works: nothing.
secret 3 "$old"
answers OK
pg_job deliver || fail "a synchronization of a postgresql at the same rotation failed: $(cat "$A/out")"
pg_untouched "the Secret has the rotation and a password that works"
[ "$(cat "$A/asked")" = "$old" ] || fail "the job does not try the password of the Secret on the standard input of psql"
nowhere "$old"
# The same, and PostgreSQL refuses the password: the user was dropped by hand, or a release stopped half-way.
for answer in "$wrong" 'FATAL:  role "att_demo" is not permitted to log in'; do
  answers "$answer" OK OK 0
  echo OK >"$A/login.next"
  pg_job deliver || fail "a delivery after a postgresql answered '$answer' failed: $(cat "$A/out")"
  [ "$(head -1 "$A/asked")" = "$old" ] && sed -i 1d "$A/asked" || fail "the job does not try the password of the Secret first"
  again="$(pg_delivered "a password that a postgresql refuses" "$create")" # not in the test: a delivery that fails must stop here
  [ "$again" != "$old" ] || fail "the job delivered the password that the postgresql refuses"
  nowhere "$old"
done
# The same, and PostgreSQL does not say: no answer, or no connection left. A password that works is not replaced.
for answer in "Connection refused" "FATAL:  sorry, too many clients already" "FATAL:  remaining connection slots are reserved for roles with the SUPERUSER attribute"; do
  answers "$answer" OK OK 0
  if pg_job deliver; then fail "the job succeeded although the postgresql did not say whether the password works"; fi
  pg_untouched "the postgresql answered '$answer' to the login"
  grep -q 'nothing was altered$' "$A/out" || fail "the job does not say that it altered nothing: $(cat "$A/out")"
done
# PostgreSQL refuses both statements that set the password: the log names the step, and has no password.
secret
answers OK ERR ERR
if pg_job deliver; then fail "the job succeeded although the postgresql refused the new password"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that the postgresql refused into the Secret"
grep -q "the alteration of the user att_demo failed" "$A/out" || fail "the log of the job does not say which step failed: $(cat "$A/out")"
grep -qxE '[0-9a-f]{64}' <<<"$(pg_altered)" || fail "the stand-in of psql was not asked for a password"
nowhere "$(pg_altered)"
# A connection opened with the former password stays: the new one is not delivered.
for answer in "OK OK 1" "OK OK ERR"; do
  # shellcheck disable=SC2086 # one answer per word
  answers OK $answer
  if pg_job deliver; then fail "the job succeeded although a connection of the former password stayed"; fi
  [ ! -e "$A/patch" ] || fail "the job wrote a password into the Secret although a connection of the former one stayed"
  nowhere "$(pg_altered)"
done
# The new password is refused through the Service: nothing is written.
answers "$wrong" OK OK 0
if pg_job deliver; then fail "the job succeeded although the new password is refused"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that does not work into the Secret"
nowhere "$(pg_altered)"

# The end: no new connection, none left, then what the user owns goes to app_owner, what was granted to it is
# revoked, and it is dropped.
answers OK 1 OK 0 OK
pg_job end || fail "the end of an attachment to a postgresql failed: $(cat "$A/out")"
[ "$(cat "$A/asked")" = "$(printf '%s\n' "SELECT count(*) FROM pg_roles WHERE rolname = 'att_demo';" \
  'ALTER ROLE "att_demo" NOLOGIN;' "${pg_closed[@]}" \
  'REASSIGN OWNED BY "att_demo" TO app_owner;' 'DROP OWNED BY "att_demo";' 'DROP ROLE "att_demo";')" ] ||
  fail "the end does not forbid the user att_demo to log in, close its connections, keep what it owns and drop it: $(cat "$A/asked")"
[ "$(grep -c . "$A/calls")" = 5 ] && [ "$(head -1 "$A/calls")" = "kubectl -n a2p-pg-orders exec -i postgresql-0 -c postgresql -- sh -c SCRIPT postgresql.sh drop att_demo" ] &&
  [ "$(sed 1d "$A/calls" | sort -u)" = "psql --quiet --no-psqlrc --no-align --tuples-only --set=ON_ERROR_STOP=1 --username=postgres --dbname=app PGCONNECT_TIMEOUT=10 PGOPTIONS=-c statement_timeout=30s -c search_path=pg_catalog " ] ||
  fail "the end does more than one command in the pod of the service, as its superuser and through its socket: $(cat "$A/calls")"
nowhere
# A user that does not exist is dropped: PostgreSQL would refuse to drop it.
answers OK 0
pg_job end || fail "the end of an attachment to a postgresql failed for a user that does not exist: $(cat "$A/out")"
[ "$(cat "$A/asked")" = "SELECT count(*) FROM pg_roles WHERE rolname = 'att_demo';" ] || fail "the end drops a user that the postgresql does not have"
# A connection that stays, a statement that fails, no answer: the user is not counted as dropped.
for answer in "1 OK 1" "1 OK 0 ERR" "1 OK ERR" "1 ERR" "ERR" "" "2"; do
  # shellcheck disable=SC2086 # one answer per word
  answers OK $answer
  if pg_job end; then fail "the end of an attachment succeeded although the postgresql answered '$answer'"; fi
  [ "$answer" = "1 OK 0 ERR" ] || ! grep -q 'DROP' "$A/asked" || fail "the end dropped the user although the postgresql answered '$answer'"
  nowhere
done
# What the job asks of the file of a kind without the pod: the address that a pod of the agent uses, and what else the Secret has.
[ "$(printf %s "$old" | sh platform/attachment/files/postgresql.sh url att_demo postgresql.a2p-pg-orders.svc)" = "postgresql://att_demo:$old@postgresql.a2p-pg-orders.svc:5432/app" ] ||
  fail "the url of a postgresql is not postgresql://USER:PASSWORD@HOST:5432/app"
[ "$(sh platform/attachment/files/postgresql.sh port)/$(sh platform/attachment/files/postgresql.sh more)" = '5432/,"database":"app"' ] ||
  fail "the Secret of an attachment to a postgresql does not get the port 5432 and the database app"
[ -z "$(sh platform/attachment/files/redis.sh more)" ] || fail "the Secret of an attachment to a redis gets more than host, port, username, password, url and rotation"
# A name is written into a statement: one with a quote is no name of an attachment, nor is a role of the
# service's own, whose end would be that of the data. Nothing is asked.
: >"$A/calls"
for user in 'att_x"y' "att_x'y" 'att_x;y' 'att_x y' app_owner postgres; do
  if printf %s "$old" | PATH="$A/bin:$PATH" sh platform/attachment/files/postgresql.sh alter "$user" >/dev/null 2>&1 ||
    PATH="$A/bin:$PATH" sh platform/attachment/files/postgresql.sh drop "$user" >/dev/null 2>&1 || [ -s "$A/calls" ]; then
    fail "the commands of a postgresql write the user $user into a statement"
  fi
done

# An attachment to a rabbitmq: the same objects, with rights on the pod rabbitmq-0 and the commands of that kind.
rmq_values=name=demo,owner=alice,serviceKind=rabbitmq,service=orders,serviceNamespace=a2p-rmq-orders,namespace=team,alias=queue,rotation=3
attachment="$(helm template a2p-att-demo platform/attachment --set "$rmq_values")" || fail "platform/attachment does not render for a rabbitmq"
jq -e --rawfile commands platform/attachment/files/rabbitmq.sh '
  [{apiGroups: [""], resources: ["pods"], resourceNames: ["rabbitmq-0"], verbs: ["get"]},
    {apiGroups: [""], resources: ["pods/exec"], resourceNames: ["rabbitmq-0"], verbs: ["create"]}] as $reach |
  (map(select(.kind == "Role" and .metadata.namespace == "a2p-rmq-orders") | .rules)) == [$reach, $reach] and
  map(select(.kind == "Secret"))[0].metadata.annotations["a2p.chussenot.github.io/service"] == "rabbitmq.orders" and
  (map(select(.kind == "Job")) | sort_by(.metadata.name) | map(.spec.template.spec.containers[0].command[4:])) == [
    ["deliver", $commands, "rabbitmq", "demo", "a2p-rmq-orders", "team", "queue", "3"], ["end", $commands, "rabbitmq", "demo", "a2p-rmq-orders"]]
' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$attachment" | jq -s .)" >/dev/null ||
  fail "an attachment to a rabbitmq does not reach the pod rabbitmq-0 alone, with the commands of platform/attachment/files/rabbitmq.sh"

# The two scripts for a rabbitmq, with the stand-in for kubectl above, one for rabbitmqctl and one for Erlang, whose
# client logs in. $A/login is what the broker answers to a login of the attachment's user, and $A/admin has a line
# for each call of rabbitmqctl: OK, the number it ends with, NONE for a list without a line, or the lines of a list.
cat >"$A/bin/rabbitmqctl" <<'SH'
#!/bin/sh
echo "rabbitmqctl $*" >>"$A/calls"
asked="$(cat)"
[ -z "$asked" ] || printf '%s\n' "$asked" >>"$A/asked"
said="$(head -1 "$A/admin")"
sed -i 1d "$A/admin"
case "$said" in
  "") echo "Error: unable to perform an operation on node 'rabbit@localhost'" >&2; exit 69 ;;
  OK | NONE) ;;
  # An error that repeats what the command was given.
  [0-9]*) echo "Error: $* $asked" >&2; exit "$said" ;;
  *) printf '%b\n' "$said" ;;
esac
SH
cat >"$A/bin/erl" <<'SH'
#!/bin/sh
# The program is an argument of several lines: not kept.
shown=""
for argument in "$@"; do
  case "$argument" in *"
"*) argument=PROGRAM ;; esac
  shown="$shown $argument"
done
echo "erl$shown" >>"$A/calls"
password="$(cat)"
printf 'LOGIN %s\n' "$password" >>"$A/asked"
said="$(cat "$A/login")"
# $A/login.next is what it says from the second login on.
[ ! -e "$A/login.next" ] || mv -f "$A/login.next" "$A/login"
# A failure of Erlang that shows what it read.
[ -n "$said" ] || { echo "erl: crash with $password" >&2; exit 1; }
echo "$said"
SH
# What waits, for a connection that is closing or for the job of another attachment, does not wait here.
printf '#!/bin/sh\necho "sleep $*" >>"$A/calls"\n' >"$A/bin/sleep"
export LOCK="$A/lock"
chmod +x "$A/bin/rabbitmqctl" "$A/bin/erl" "$A/bin/sleep"
# Where the image has the client.
mkdir -p "$A/rabbitmq/plugins/amqp_client-1/ebin"
# rmq_job ACTION: with the values of the chart above. What it prints is in $A/out.
rmq_job() {
  rm -f "$A/patch"
  : >"$A/calls"
  : >"$A/asked"
  PATH="$A/bin:$PATH" RABBITMQ_HOME="$A/rabbitmq" sh platform/attachment/files/job.sh "$1" "$(cat platform/attachment/files/rabbitmq.sh)" rabbitmq demo a2p-rmq-orders team queue 3 >"$A/out" 2>&1
}
# rmq_answers LOGIN ADMIN...: what the broker says to a login of the user, and to each call of rabbitmqctl.
rmq_answers() {
  rm -f "$A/login.next"
  echo "$1" >"$A/login"
  shift
  printf '%s\n' "$@" >"$A/admin"
}
# rmq_altered: the password that rabbitmqctl got on its standard input, if it did.
rmq_altered() { grep -v '^LOGIN ' "$A/asked" | sort -u; }
ctl="rabbitmqctl --quiet --timeout 30"
# What closes the connections of the user, and looks that none is left.
rmq_closed=("$ctl close_all_user_connections att_demo the credential was replaced or ended" "$ctl list_connections user --no-table-headers")
# rmq_delivered WHAT COMMAND...: the job gave the user a new password with these commands of rabbitmqctl, no tag
# and every right in the virtual host, tried the password through the Service, and wrote it, with the rest, into the Secret.
rmq_delivered() {
  local what="$1" password
  shift
  password="$(rmq_altered)"
  grep -qxE '[0-9a-f]{64}' <<<"$password" || fail "$what: the password of an attachment to a rabbitmq is not 32 random bytes in hexadecimal, the same for each command"
  jq -e --arg password "$password" '. == {stringData: {host: "rabbitmq.a2p-rmq-orders.svc", port: "5672", username: "att_demo", password: $password,
    vhost: "/", url: "amqp://att_demo:\($password)@rabbitmq.a2p-rmq-orders.svc:5672/%2F", rotation: "3"}}' "$A/patch" >/dev/null ||
    fail "$what: the Secret does not get host, port, username, password, vhost, url and rotation, with the password that the service has"
  # The password is the standard input of each command that sets it, then of the login. When there was a former one, a
  # client that gave it has 10 seconds to open its connection: the end of the connections comes after them.
  [ "$(cat "$A/asked")" = "$(for _ in "$@"; do echo "$password"; done; echo "LOGIN $password")" ] &&
    [ "$(grep -E '^(rabbitmqctl|sleep) ' "$A/calls")" = "$(for command in "$@"; do echo "$ctl $command att_demo"; done
      printf '%s\n' "$ctl set_user_tags att_demo" "$ctl set_permissions --vhost / att_demo .* .* .*"
      [ "$#" != 1 ] || echo "sleep 11"
      printf '%s\n' "${rmq_closed[@]}")" ] ||
    fail "$what: the job does not give the password on standard input, take the tags off the user, give it the virtual host, close its connections, then log in: $(sed -E 's/[0-9a-f]{64}/.../g' "$A/asked" "$A/calls")"
  grep -qx "erl -noshell -pa $A/rabbitmq/plugins/amqp_client-1/ebin -eval PROGRAM -extra att_demo rabbitmq.a2p-rmq-orders.svc 5672" "$A/calls" ||
    fail "$what: the login is not tried through the Service, with the client of the image"
  nowhere "$password"
  echo "$password"
}
# rmq_untouched WHY: no call of rabbitmqctl, and nothing written.
rmq_untouched() {
  [ ! -e "$A/patch" ] && ! grep -q '^rabbitmqctl ' "$A/calls" || fail "$1, and the job altered the user or the Secret all the same"
}

# A Secret without data: rabbitmqctl ends with 67 for a user that does not exist, which is then made.
secret
rmq_answers ok 67 OK OK OK OK NONE
rmq_job deliver || fail "the first delivery to a rabbitmq failed: $(cat "$A/out")"
first="$(rmq_delivered "a first delivery to a rabbitmq" change_password add_user)"
grep -q '^kubectl -n a2p-rmq-orders exec -i rabbitmq-0 -c rabbitmq -- sh -c SCRIPT rabbitmq.sh alter att_demo$' "$A/calls" || fail "the job does not reach the pod rabbitmq-0 of the service"
# Another rotation: the user exists, and gets the password. The error of before repeated it: not in the log of the job.
secret 2 "$old"
rmq_answers ok OK OK OK OK NONE
rmq_job deliver || fail "a rotation of a rabbitmq failed: $(cat "$A/out")"
[ "$(rmq_delivered "a rotation of a rabbitmq" change_password)" != "$first" ] || fail "two deliveries to a rabbitmq make the same password"
# The rotation of the file, and a password that works: nothing.
secret 3 "$old"
rmq_answers ok
rmq_job deliver || fail "a synchronization of a rabbitmq at the same rotation failed: $(cat "$A/out")"
rmq_untouched "the Secret has the rotation and a password that the rabbitmq accepts"
[ "$(cat "$A/asked")" = "LOGIN $old" ] || fail "the job does not try the password of the Secret on the rabbitmq"
nowhere "$old"
# The same, and the broker refuses the password or the virtual host: the user was deleted by hand, or lost its rights.
rmq_answers refused 67 OK OK OK OK NONE
echo ok >"$A/login.next"
rmq_job deliver || fail "a delivery after a rabbitmq refused the password failed: $(cat "$A/out")"
[ "$(head -1 "$A/asked")" = "LOGIN $old" ] && sed -i 1d "$A/asked" || fail "the job does not try the password of the Secret first"
[ "$(rmq_delivered "a password that a rabbitmq refuses" change_password add_user)" != "$old" ] || fail "the job delivered the password that the rabbitmq refuses"
nowhere "$old"
# The same, and the broker does not say: Erlang fails, or the client gets no answer. A password that works is not replaced.
for answer in "" "no answer"; do
  rmq_answers "$answer" OK OK OK OK NONE
  if rmq_job deliver; then fail "the job succeeded although the rabbitmq did not say whether the password works"; fi
  rmq_untouched "the rabbitmq answered '$answer' to the login"
  grep -q 'nothing was altered$' "$A/out" || fail "the job does not say that it altered nothing: $(cat "$A/out")"
  nowhere "$old"
done
# rabbitmqctl fails with an error that repeats the password: the log names the step, and has no password. A user is
# made only when the broker said that it has none; one without its rights, or with a connection of the former password, is not delivered.
secret
stays="$(printf 'OK att_demo %.0s' 1 2 3 4 5 6 7 8 9 10)"
for answer in "69" "67 70" "OK 70" "OK OK 70" "OK OK OK 70" "OK OK OK OK 70" "OK OK OK $stays OK NONE"; do
  # shellcheck disable=SC2086 # one answer per word
  rmq_answers ok $answer
  if rmq_job deliver; then fail "the job succeeded although rabbitmqctl ended with $answer"; fi
  [ ! -e "$A/patch" ] || fail "the job wrote a password into the Secret although rabbitmqctl ended with $answer"
  grep -qE "the alteration of the user att_demo failed|the user att_demo did not get its rights|connection" "$A/out" || fail "the log of the job does not say which step failed: $(cat "$A/out")"
  [ "$answer" != 69 ] || ! grep -q add_user "$A/calls" || fail "the job makes a user although the rabbitmq did not say that it has none"
  nowhere "$(rmq_altered)"
done
# The new password is refused through the Service: nothing is written.
rmq_answers refused OK OK OK OK NONE
if rmq_job deliver; then fail "the job succeeded although the rabbitmq refuses the new password"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that does not work on the rabbitmq into the Secret"
nowhere "$(rmq_altered)"

# The end: the user is deleted and the broker has it no more, then its connections are closed, so that none is opened
# in between, until none is left. rabbitmqctl succeeds for a user that does not exist: one never made, or already dropped, is dropped.
ended="$(printf '%s\n' "kubectl -n a2p-rmq-orders exec -i rabbitmq-0 -c rabbitmq -- sh -c SCRIPT rabbitmq.sh drop att_demo" "$ctl delete_user att_demo" \
  "$ctl list_users --no-table-headers" "${rmq_closed[@]}")"
for lists in "NONE OK NONE" 'att_other\t[] OK att_other\natt_demo-2' 'att_demo-2\t[] OK att_demo\natt_other OK NONE'; do
  # shellcheck disable=SC2086 # one answer per word
  rmq_answers ok OK $lists
  rmq_job end || fail "the end of an attachment to a rabbitmq failed, the broker having answered '$lists': $(cat "$A/out")"
  [ "$(head -5 "$A/calls")" = "$ended" ] && [ "$(sed 1,5d "$A/calls" | grep -v '^sleep ')" = "$(if grep -q 'att_demo\\n' <<<"$lists"; then printf '%s\n' "${rmq_closed[@]}"; fi)" ] ||
    fail "the end does not delete the user att_demo, look that the rabbitmq has it no more, and close its connections: $(cat "$A/calls")"
  nowhere
done
# A user that stays, a connection that does not close, a command that fails, no answer: the user is not counted as dropped.
for answer in "70" "OK 70" "OK" 'OK att_demo\t[] OK NONE' "OK NONE" "OK NONE 70" "OK NONE OK" "OK NONE $stays OK NONE"; do
  # shellcheck disable=SC2086 # one answer per word
  rmq_answers ok $answer
  if rmq_job end; then fail "the end of an attachment succeeded although the rabbitmq answered '$answer'"; fi
  grep -q "the user att_demo could not be dropped" "$A/out" || fail "the log of the job does not say that the user stays: $(cat "$A/out")"
  nowhere
done
# One job at a time is at work in the pod: another one waits outside of it, then fails, and nothing is touched.
secret 3 "$old"
exec 8>"$LOCK"
flock -n 8 || fail "a job of a rabbitmq that ended keeps the lock"
for action in deliver end; do
  rmq_answers ok OK NONE OK NONE
  if rmq_job "$action" 8>&-; then fail "two jobs are at work in the pod of a rabbitmq at the same time: $action"; fi
  if grep -qE '^(rabbitmqctl|erl) ' "$A/calls"; then fail "a job of a rabbitmq is at work while another one has the lock: $action"; fi
  [ "$(grep -c '^sleep 2$' "$A/calls")" = 25 ] && grep -q "the jobs of other attachments kept the service busy" "$A/out" || fail "a job does not wait for another one, or its log does not say so: $(cat "$A/out")"
done
# It goes on when the other one has ended, which the first wait stands for here.
printf '#!/bin/sh\necho "sleep $*" >>"$A/calls"\nrm -f "$LOCK"\n' >"$A/bin/sleep"
rmq_answers ok OK NONE OK NONE
rmq_job end 8>&- && [ "$(grep -c '^sleep 2$' "$A/calls")" = 1 ] || fail "a job does not go on after the one that it waited for: $(cat "$A/out")"
exec 8>&-
printf '#!/bin/sh\necho "sleep $*" >>"$A/calls"\n' >"$A/bin/sleep"
# What the job asks of the file of a kind without the pod: the address that a pod of the agent uses, and what else the Secret has.
[ "$(printf %s "$old" | sh platform/attachment/files/rabbitmq.sh url att_demo rabbitmq.a2p-rmq-orders.svc)" = "amqp://att_demo:$old@rabbitmq.a2p-rmq-orders.svc:5672/%2F" ] ||
  fail "the url of a rabbitmq is not amqp://USER:PASSWORD@HOST:5672/%2F"
[ "$(sh platform/attachment/files/rabbitmq.sh port)/$(sh platform/attachment/files/rabbitmq.sh more)" = '5672/,"vhost":"/"' ] ||
  fail "the Secret of an attachment to a rabbitmq does not get the port 5672 and the virtual host /"
# A name is a part of an address and a line of a list: one with another character is no name of an attachment, nor
# is a user that no attachment made. A password that the job did not make is no part of an address. Nothing is asked.
: >"$A/calls"
for user in 'att_x"y' "att_x'y" 'att_x:y' 'att_x@y' 'att_x y' guest; do
  if printf %s "$old" | PATH="$A/bin:$PATH" sh platform/attachment/files/rabbitmq.sh alter "$user" >/dev/null 2>&1 ||
    PATH="$A/bin:$PATH" sh platform/attachment/files/rabbitmq.sh drop "$user" >/dev/null 2>&1 || [ -s "$A/calls" ]; then
    fail "the commands of a rabbitmq take $user for the user of an attachment"
  fi
done
[ "$(printf 'x@elsewhere' | PATH="$A/bin:$PATH" sh platform/attachment/files/rabbitmq.sh login att_demo rabbitmq.a2p-rmq-orders.svc)" = refused ] && [ ! -s "$A/calls" ] ||
  fail "the commands of a rabbitmq try a password that the job did not make"

# An attachment to a mysql: the same objects, with rights on the pod mysql-0 and the commands of that kind.
mysql_values=name=demo,owner=alice,serviceKind=mysql,service=orders,serviceNamespace=a2p-mysql-orders,namespace=team,alias=db,rotation=3
attachment="$(helm template a2p-att-demo platform/attachment --set "$mysql_values")" || fail "platform/attachment does not render for a mysql"
jq -e --rawfile commands platform/attachment/files/mysql.sh '
  [{apiGroups: [""], resources: ["pods"], resourceNames: ["mysql-0"], verbs: ["get"]},
    {apiGroups: [""], resources: ["pods/exec"], resourceNames: ["mysql-0"], verbs: ["create"]}] as $reach |
  (map(select(.kind == "Role" and .metadata.namespace == "a2p-mysql-orders") | .rules)) == [$reach, $reach] and
  map(select(.kind == "Secret"))[0].metadata.annotations["a2p.chussenot.github.io/service"] == "mysql.orders" and
  (map(select(.kind == "Job")) | sort_by(.metadata.name) | map(.spec.template.spec.containers[0].command[4:])) == [
    ["deliver", $commands, "mysql", "demo", "a2p-mysql-orders", "team", "db", "3"], ["end", $commands, "mysql", "demo", "a2p-mysql-orders"]]
' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$attachment" | jq -s .)" >/dev/null ||
  fail "an attachment to a mysql does not reach the pod mysql-0 alone, with the commands of platform/attachment/files/mysql.sh"

# The two scripts for a mysql, with the stand-in for kubectl above and one for the mysql client. $A/login is what
# MySQL answers to a login of the attachment's user, and $A/admin has a line for each call of the administrator.
cat >"$A/bin/mysql" <<'SH'
#!/bin/sh
# With its environment: a password must not be there either.
echo "mysql $* $(env | grep '^MYSQL' | sort | tr '\n' ' ')" >>"$A/calls"
asked="$(cat)"
printf '%s\n' "$asked" >>"$A/asked"
case " $* " in
  *" --host="*)
    said="$(cat "$A/login")"
    # $A/login.next is what it says from the second login on.
    [ ! -e "$A/login.next" ] || mv -f "$A/login.next" "$A/login"
    # As the client does without a terminal, it asks for the password on its standard error.
    printf 'Enter password: ' >&2
    [ "$said" != OK ] || { echo 1; exit 0; }
    echo "$said" >&2
    exit 1
    ;;
esac
said="$(head -1 "$A/admin")"
sed -i 1d "$A/admin"
case "$said" in
  "") exit 1 ;;
  OK) ;;
  # As the client does, an error of syntax shows the statement that failed.
  ERR)
    printf "ERROR 1064 (42000) at line 2: You have an error in your SQL syntax near '%s'\n" "$asked" >&2
    exit 1
    ;;
  *) echo "$said" | tr , '\n' ;;
esac
SH
# The end waits a second for a connection to close: not here.
printf '#!/bin/sh\necho "sleep $*" >>"$A/calls"\n' >"$A/bin/sleep"
chmod +x "$A/bin/mysql" "$A/bin/sleep"
# mysql_job ACTION: with the values of the chart above. What it prints is in $A/out.
mysql_job() {
  rm -f "$A/patch"
  : >"$A/calls"
  : >"$A/asked"
  PATH="$A/bin:$PATH" sh platform/attachment/files/job.sh "$1" "$(cat platform/attachment/files/mysql.sh)" mysql demo a2p-mysql-orders team db 3 >"$A/out" 2>&1
}
administrator="mysql --user=root --batch --skip-column-names --connect-timeout=10"
# mysql_altered: the password that the administrator gave the user, if it did.
mysql_altered() { sed -nE "s/^(CREATE USER 'att_demo'@'%' IDENTIFIED BY '([0-9a-f]*)'|ALTER USER 'att_demo'@'%' IDENTIFIED BY '([0-9a-f]*)' ACCOUNT UNLOCK);\$/\\2\\3/p" "$A/asked" | sort -u; }
# mysql_delivered WHAT STATEMENT...: the job gave the user a new password with these statements, tried it through
# the Service, and wrote it, with the rest, into the Secret.
mysql_delivered() {
  local what="$1" password
  shift
  password="$(mysql_altered)"
  grep -qxE '[0-9a-f]{64}' <<<"$password" || fail "$what: the password of an attachment to a mysql is not 32 random bytes in hexadecimal, the same in each statement"
  jq -e --arg password "$password" '. == {stringData: {host: "mysql.a2p-mysql-orders.svc", port: "3306", username: "att_demo", password: $password,
    database: "app", url: "mysql://att_demo:\($password)@mysql.a2p-mysql-orders.svc:3306/app", rotation: "3"}}' "$A/patch" >/dev/null ||
    fail "$what: the Secret does not get host, port, username, password, database, url and rotation, with the password that the service has"
  # Each statement with the password comes after what keeps it out of the general log of MySQL; then the rights
  # of the user, on app and nowhere else; then its connections, which outlive a password; then the login, whose standard input is the password.
  [ "$(cat "$A/asked")" = "$(for statement in "$@"; do printf '%s\n' "SET SESSION sql_log_off = 1;" "${statement//PASSWORD/\'$password\'}"; done
    printf '%s\n' "GRANT ALL PRIVILEGES ON \`app\`.* TO 'att_demo'@'%';" "$open" "$password")" ] ||
    fail "$what: the job does not give the password without a trace in the log of MySQL, give the user its rights on app, look for its connections, then log in: $(sed -E 's/[0-9a-f]{64}/.../g' "$A/asked")"
  grep -qx 'mysql --user=att_demo --password --host=mysql.a2p-mysql-orders.svc --port=3306 --protocol=tcp --connect-timeout=10 --batch --skip-column-names --execute=SELECT 1 ' "$A/calls" ||
    fail "$what: the login is not tried through the Service, without a database, with a password that the client asks for"
  [ "$(grep '^mysql --user=root' "$A/calls" | sort -u)" = "$administrator " ] || fail "$what: the administrator does not come through the socket, without a password: $(cat "$A/calls")"
  nowhere "$password"
  echo "$password"
}
# mysql_untouched WHY: no statement of the administrator, and nothing written.
mysql_untouched() {
  [ ! -e "$A/patch" ] && ! grep -qE 'USER|GRANT' "$A/asked" || fail "$1, and the job altered the user or the Secret all the same"
}
create="CREATE USER 'att_demo'@'%' IDENTIFIED BY PASSWORD;"
alter="ALTER USER 'att_demo'@'%' IDENTIFIED BY PASSWORD ACCOUNT UNLOCK;"
open="SELECT id FROM information_schema.processlist WHERE user = 'att_demo' AND host <> '%' OR user = 'unauthenticated user';"
left="SELECT id FROM information_schema.processlist WHERE user = 'att_demo' AND host <> '%';"
wrong="ERROR 1045 (28000): Access denied for user 'att_demo'@'10.244.0.9' (using password: YES)"

# A Secret without data: the user is made.
secret
answers OK OK OK OK
mysql_job deliver || fail "the first delivery to a mysql failed: $(cat "$A/out")"
first="$(mysql_delivered "a first delivery to a mysql" "$create")"
grep -q '^kubectl -n a2p-mysql-orders exec -i mysql-0 -c mysql -- sh -c SCRIPT mysql.sh alter att_demo$' "$A/calls" || fail "the job does not reach the pod mysql-0 of the service"
# Another rotation: the creation fails for a user that exists, here with an error that repeats the statement, and the
# user gets the password. Neither is in the log of the job.
secret 2 "$old"
answers OK ERR OK OK OK
mysql_job deliver || fail "a rotation of a mysql failed: $(cat "$A/out")"
again="$(mysql_delivered "a rotation of a mysql" "$create" "$alter")" # not in the test: a delivery that fails must stop here
[ "$again" != "$first" ] || fail "two deliveries to a mysql make the same password"
# The rotation of the file, and a password that works: nothing.
secret 3 "$old"
answers OK
mysql_job deliver || fail "a synchronization of a mysql at the same rotation failed: $(cat "$A/out")"
mysql_untouched "the Secret has the rotation and a password that works"
[ "$(cat "$A/asked")" = "$old" ] || fail "the job does not try the password of the Secret on the standard input of the mysql client"
nowhere "$old"
# The same, and MySQL refuses the password: the user was dropped by hand, a release stopped half-way, or the
# service was made again and has no user for another host than its own.
for answer in "$wrong" "ERROR 3118 (HY000): Access denied for user 'att_demo'@'10.244.0.9'. Account is locked." \
  "ERROR 1130 (HY000): Host '10.244.0.9' is not allowed to connect to this MySQL server"; do
  answers "$answer" OK OK OK
  echo OK >"$A/login.next"
  mysql_job deliver || fail "a delivery after a mysql answered '$answer' failed: $(cat "$A/out")"
  [ "$(head -1 "$A/asked")" = "$old" ] && sed -i 1d "$A/asked" || fail "the job does not try the password of the Secret first"
  again="$(mysql_delivered "a password that a mysql refuses" "$create")" # not in the test: a delivery that fails must stop here
  [ "$again" != "$old" ] || fail "the job delivered the password that the mysql refuses"
  nowhere "$old"
done
# The same, and MySQL does not say: no answer, or no connection left. A password that works is not replaced.
for answer in "ERROR 2003 (HY000): Can't connect to MySQL server on 'mysql.a2p-mysql-orders.svc:3306' (111)" "ERROR 1040 (HY000): Too many connections" \
  "ERROR 2005 (HY000): Unknown MySQL server host 'mysql.a2p-mysql-orders.svc' (-2)" "ERROR 2013 (HY000): Lost connection to MySQL server at 'reading initial communication packet', system error: 110"; do
  answers "$answer" OK OK OK
  if mysql_job deliver; then fail "the job succeeded although the mysql did not say whether the password works"; fi
  mysql_untouched "the mysql answered '$answer' to the login"
  grep -q 'nothing was altered$' "$A/out" || fail "the job does not say that it altered nothing: $(cat "$A/out")"
done
# MySQL refuses both statements that set the password: the log names the step, and has no password.
secret
answers OK ERR ERR
if mysql_job deliver; then fail "the job succeeded although the mysql refused the new password"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that the mysql refused into the Secret"
grep -q "the alteration of the user att_demo failed" "$A/out" || fail "the log of the job does not say which step failed: $(cat "$A/out")"
grep -qxE '[0-9a-f]{64}' <<<"$(mysql_altered)" || fail "the stand-in of the mysql client was not asked for a password"
nowhere "$(mysql_altered)"
# The user gets no right: nothing is written.
answers OK OK ERR
if mysql_job deliver; then fail "the job succeeded although the user got no right on app"; fi
[ ! -e "$A/patch" ] || fail "the job wrote the password of a user without rights into the Secret"
nowhere "$(mysql_altered)"
# The connections opened with the former password are closed before the new one is delivered, and it is not delivered
# when one stays.
answers OK OK OK 41,42 OK OK
mysql_job deliver || fail "a delivery to a mysql failed for a user with connections: $(cat "$A/out")"
[ "$(grep -v '^[0-9a-f]*$' "$A/asked" | tail -4)" = "$(printf '%s\n' "$open" "KILL 41;" "KILL 42;" "$left")" ] || fail "a delivery does not close the connections of the user att_demo"
rm -f "$A/patch"
stays="$(printf '41 OK %.0s' 1 2 3 4 5 6 7 8 9 10) 41"
for answer in "OK OK ERR" "OK OK $stays"; do
  # shellcheck disable=SC2086 # one answer per word
  answers OK $answer
  if mysql_job deliver; then fail "the job succeeded although a connection of the former password stayed"; fi
  [ ! -e "$A/patch" ] || fail "the job wrote a password into the Secret although a connection of the former one stayed"
  nowhere "$(mysql_altered)"
done
# The new password is refused through the Service: nothing is written.
answers "$wrong" OK OK OK
if mysql_job deliver; then fail "the job succeeded although the new password is refused"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that does not work into the Secret"
nowhere "$(mysql_altered)"

# The end: the user is dropped, with its events, then the open connections are closed, as a session outlives its account.
drop="DROP USER IF EXISTS 'att_demo'@'%';"
answers OK OK 41,42 OK OK
mysql_job end || fail "the end of an attachment to a mysql failed: $(cat "$A/out")"
[ "$(cat "$A/asked")" = "$(printf '%s\n' "$drop" "$open" "KILL 41;" "KILL 42;" "$left")" ] ||
  fail "the end does not drop the user att_demo and close its connections: $(cat "$A/asked")"
[ "$(cat "$A/calls")" = "$(printf '%s\n' "kubectl -n a2p-mysql-orders exec -i mysql-0 -c mysql -- sh -c SCRIPT mysql.sh drop att_demo" \
  "$administrator " "$administrator " "$administrator --force " "sleep 1" "$administrator ")" ] ||
  fail "the end does more than one command in the pod of the service, as its administrator and through its socket: $(cat "$A/calls")"
nowhere
# A user that does not exist is dropped, with the same statements: MySQL refuses none of them. A connection
# that ended before it could be closed is no failure.
answers OK OK OK
mysql_job end || fail "the end of an attachment to a mysql failed for a user that does not exist: $(cat "$A/out")"
[ "$(cat "$A/asked")" = "$(printf '%s\n' "$drop" "$open")" ] || fail "the end of a user that the mysql does not have asks for more than its removal: $(cat "$A/asked")"
answers OK OK 41 ERR OK
mysql_job end || fail "the end of an attachment to a mysql failed for a connection that ended by itself: $(cat "$A/out")"
# A connection that stays, a statement that fails, no answer: the job fails, and Argo CD runs it again.
stays="OK$(printf ' 41 OK%.0s' 1 2 3 4 5 6 7 8 9 10) 41"
for answer in "$stays" "ERR" "OK ERR" "OK 41 OK ERR" ""; do
  # shellcheck disable=SC2086 # one answer per word
  answers OK $answer
  if mysql_job end; then fail "the end of an attachment succeeded although the mysql answered '$answer'"; fi
  nowhere
done
# shellcheck disable=SC2086 # one answer per word
answers OK $stays
if mysql_job end || ! grep -q "a connection of the user att_demo did not close" "$A/out"; then fail "the end does not say that a connection of the user stayed"; fi
# What the job asks of the file of a kind without the pod: the address that a pod of the agent uses, and what else the Secret has.
[ "$(printf %s "$old" | sh platform/attachment/files/mysql.sh url att_demo mysql.a2p-mysql-orders.svc)" = "mysql://att_demo:$old@mysql.a2p-mysql-orders.svc:3306/app" ] ||
  fail "the url of a mysql is not mysql://USER:PASSWORD@HOST:3306/app"
[ "$(sh platform/attachment/files/mysql.sh port)/$(sh platform/attachment/files/mysql.sh more)" = '3306/,"database":"app"' ] ||
  fail "the Secret of an attachment to a mysql does not get the port 3306 and the database app"
# A name is written into a statement: one with a quote is no name of an attachment, nor is an account of the
# service's own, nor one longer than MySQL's 32 characters, which att_ and a name of 28 make. Nothing is asked.
: >"$A/calls"
for user in 'att_x"y' "att_x'y" 'att_x;y' 'att_x y' 'att_x`y' root mysql.sys "att_$(printf 'a%.0s' {1..29})"; do
  if printf %s "$old" | PATH="$A/bin:$PATH" sh platform/attachment/files/mysql.sh alter "$user" >/dev/null 2>&1 ||
    PATH="$A/bin:$PATH" sh platform/attachment/files/mysql.sh drop "$user" >/dev/null 2>&1 || [ -s "$A/calls" ]; then
    fail "the commands of a mysql write the user $user into a statement"
  fi
done
answers OK OK OK OK
printf %s "$old" | PATH="$A/bin:$PATH" sh platform/attachment/files/mysql.sh alter "att_$(printf 'a%.0s' {1..28})" || fail "the commands of a mysql refuse the user of an attachment of 28 characters"

# An attachment to a kafka: the same objects, with rights on the pod kafka-0 and the commands of that kind.
kafka_values=name=demo,owner=alice,serviceKind=kafka,service=orders,serviceNamespace=a2p-kafka-orders,namespace=team,alias=events,rotation=3
attachment="$(helm template a2p-att-demo platform/attachment --set "$kafka_values")" || fail "platform/attachment does not render for a kafka"
jq -e --rawfile commands platform/attachment/files/kafka.sh '
  [{apiGroups: [""], resources: ["pods"], resourceNames: ["kafka-0"], verbs: ["get"]},
    {apiGroups: [""], resources: ["pods/exec"], resourceNames: ["kafka-0"], verbs: ["create"]}] as $reach |
  (map(select(.kind == "Role" and .metadata.namespace == "a2p-kafka-orders") | .rules)) == [$reach, $reach] and
  map(select(.kind == "Secret"))[0].metadata.annotations["a2p.chussenot.github.io/service"] == "kafka.orders" and
  (map(select(.kind == "Job")) | sort_by(.metadata.name) | map(.spec.template.spec.containers[0].command[4:])) == [
    ["deliver", $commands, "kafka", "demo", "a2p-kafka-orders", "team", "events", "3"], ["end", $commands, "kafka", "demo", "a2p-kafka-orders"]]
' <<<"$(KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json <<<"$attachment" | jq -s .)" >/dev/null ||
  fail "an attachment to a kafka does not reach the pod kafka-0 alone, with the commands of platform/attachment/files/kafka.sh"

# The two scripts for a kafka, with the stand-in for kubectl above and one for each tool of Kafka. $A/login is what the
# broker answers to a login of the attachment's user, and $A/admin has a line for each call of the two other tools:
# OK, FAIL, or what the tool prints.
cat >"$A/bin/kafka-configs.sh" <<'SH'
#!/bin/sh
echo "${0##*/} $*" >>"$A/calls"
cat /dev/fd/3 >>"$A/patience"
asked=""
case " $* " in *" --add-config-file /dev/stdin "*) asked="$(cat /dev/stdin)" ;; esac
[ -z "$asked" ] || printf '%s\n' "$asked" >>"$A/asked"
said="$(head -1 "$A/admin")"
sed -i 1d "$A/admin"
case "$said" in
  OK) ;;
  # As Kafka does, an error has the setting that it refused.
  "" | FAIL) echo "Invalid credential property $asked"; echo "Error while executing config command $asked" >&2; exit 1 ;;
  *) echo "$said" ;;
esac
SH
cp "$A/bin/kafka-configs.sh" "$A/bin/kafka-acls.sh"
cat >"$A/bin/kafka-consumer-groups.sh" <<'SH'
#!/bin/sh
echo "${0##*/} $*" >>"$A/calls"
settings="$(cat /dev/stdin)"
printf 'LOGIN %s\n' "$(printf '%s\n' "$settings" | sed -n 's/.* password="\([^"]*\)";$/\1/p')" >>"$A/asked"
printf '%s\n' "$settings" >"$A/settings"
said="$(cat "$A/login")"
# $A/login.next is what it says from the second login on.
[ ! -e "$A/login.next" ] || mv -f "$A/login.next" "$A/login"
# As Kafka does: its answer is in what it prints, and it ends with 0 whatever happened. The settings are for the test.
echo "Error: Executing consumer group command failed due to org.apache.kafka.common.errors.$said $settings" >&2
SH
chmod +x "$A/bin/"*
# kafka_job ACTION: with the values of the chart above. What it prints is in $A/out.
kafka_job() {
  rm -f "$A/patch" "$A/settings"
  : >"$A/calls"
  : >"$A/asked"
  : >"$A/patience"
  PATH="$A/bin:$PATH" sh platform/attachment/files/job.sh "$1" "$(cat platform/attachment/files/kafka.sh)" kafka demo a2p-kafka-orders team events 3 >"$A/out" 2>&1
}
# kafka_answers LOGIN ADMIN...: what the broker says to a login of the user, and to each call of the two other tools.
kafka_answers() {
  rm -f "$A/login.next"
  echo "$1" >"$A/login"
  shift
  printf '%s\n' "$@" >"$A/admin"
}
accepted="GroupIdNotFoundException: Group a2p-login not found."
refused="SaslAuthenticationException: Authentication failed during authentication due to invalid credentials with SASL mechanism SCRAM-SHA-512"
# kafka_altered: the password that the administrator gave the user, if it did.
kafka_altered() { sed -n 's/^SCRAM-SHA-512=password=//p' "$A/asked"; }
local_tool="--bootstrap-server 127.0.0.1:9091 --command-config /dev/fd/3"
of_user="--allow-principal User:att_demo --operation All --topic * --group * --transactional-id *"
credential="--entity-type users --entity-name att_demo"
# kafka_delivered WHAT: the job gave the user a new password and its rules, tried the password through the Service, and
# wrote it, with the rest, into the Secret, which has no url.
kafka_delivered() {
  local password
  password="$(kafka_altered)"
  grep -qxE '[0-9a-f]{64}' <<<"$password" || fail "$1: the password of an attachment to a kafka is not 32 random bytes in hexadecimal"
  jq -e --arg password "$password" '. == {stringData: {host: "kafka.a2p-kafka-orders.svc", port: "9092", bootstrap: "kafka.a2p-kafka-orders.svc:9092",
    username: "att_demo", password: $password, mechanism: "SCRAM-SHA-512", protocol: "SASL_PLAINTEXT", rotation: "3"}}' "$A/patch" >/dev/null ||
    fail "$1: the Secret does not get host, port, bootstrap, username, password, mechanism, protocol and rotation alone, with the password that the service has"
  [ "$(cat "$A/asked")" = "SCRAM-SHA-512=password=$password"$'\n'"LOGIN $password" ] &&
    [ "$(grep '^kafka-' "$A/calls" | tail -3 | sed -E 's/ a2p-login-[0-9a-f]{16}$/ a2p-login-RANDOM/')" = "$(printf '%s\n' "kafka-configs.sh $local_tool --alter $credential --add-config-file /dev/stdin" \
      "kafka-acls.sh $local_tool --add $of_user" \
      "kafka-consumer-groups.sh --bootstrap-server kafka.a2p-kafka-orders.svc:9092 --command-config /dev/stdin --describe --group a2p-login-RANDOM")" ] ||
    fail "$1: the job does not give the password on standard input, then the rules, then log in through the Service: $(sed -E 's/[0-9a-f]{64}/.../g' "$A/asked" "$A/calls")"
  [ "$(cat "$A/settings")" = "$(printf '%s\n' default.api.timeout.ms=20000 request.timeout.ms=10000 security.protocol=SASL_PLAINTEXT sasl.mechanism=SCRAM-SHA-512 \
    "sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username=\"att_demo\" password=\"$password\";")" ] &&
    [ "$(sort -u "$A/patience")" = "$(printf '%s\n' default.api.timeout.ms=20000 request.timeout.ms=10000)" ] ||
    fail "$1: a tool does not get its settings, or waits longer than 20 seconds for a kafka that does not answer"
  nowhere "$password"
  echo "$password"
}
# kafka_untouched WHY: no call of the tools that administer, and nothing written.
kafka_untouched() {
  [ ! -e "$A/patch" ] && ! grep -qE '^kafka-(configs|acls)' "$A/calls" || fail "$1, and the job altered the user or the Secret all the same"
}

# A Secret without data, then another rotation.
secret
kafka_answers "$accepted" OK OK
kafka_job deliver || fail "the first delivery to a kafka failed: $(cat "$A/out")"
first="$(kafka_delivered "a first delivery to a kafka")"
grep -q '^kubectl -n a2p-kafka-orders exec -i kafka-0 -c kafka -- sh -c SCRIPT kafka.sh alter att_demo$' "$A/calls" || fail "the job does not reach the pod kafka-0 of the service"
secret 2 "$old"
kafka_answers "$accepted" OK OK
kafka_job deliver || fail "a rotation of a kafka failed: $(cat "$A/out")"
again="$(kafka_delivered "a rotation of a kafka")" # not in the test: a delivery that fails must stop here
[ "$again" != "$first" ] || fail "two deliveries to a kafka make the same password"
# The rotation of the file, and a password that works: nothing.
secret 3 "$old"
kafka_answers "$accepted"
kafka_job deliver || fail "a synchronization of a kafka at the same rotation failed: $(cat "$A/out")"
kafka_untouched "the Secret has the rotation and a password that the kafka accepts"
[ "$(cat "$A/asked")" = "LOGIN $old" ] || fail "the job does not try the password of the Secret on the kafka"
nowhere "$old"
# The same, and the broker refuses the password, or allows the user nothing: the user or its rules were deleted by hand.
for answer in "$refused" "GroupAuthorizationException: FindCoordinator request for groupId failed due to authorization failure"; do
  kafka_answers "$answer" OK OK
  echo "$accepted" >"$A/login.next"
  kafka_job deliver || fail "a delivery after a kafka refused the user failed: $(cat "$A/out")"
  [ "$(head -1 "$A/asked")" = "LOGIN $old" ] && sed -i 1d "$A/asked" || fail "the job does not try the password of the Secret first"
  again="$(kafka_delivered "a password that a kafka refuses")"
  [ "$again" != "$old" ] || fail "the job delivered the password that the kafka refuses"
  nowhere "$old"
done
# The same, and the broker does not say: no answer in time, or another error. A password that works is not replaced.
for answer in "" "TimeoutException: Timed out waiting for a node assignment." "CoordinatorLoadInProgressException: The coordinator is loading."; do
  kafka_answers "$answer" OK OK
  if kafka_job deliver; then fail "the job succeeded although the kafka did not say whether the password works"; fi
  kafka_untouched "the kafka answered '$answer' to the login"
  grep -q 'nothing was altered$' "$A/out" || fail "the job does not say that it altered nothing: $(cat "$A/out")"
  nowhere "$old"
done
# A tool fails with an error that repeats the password: the log names the step, and has no password.
secret
for answer in "FAIL" "OK FAIL"; do
  # shellcheck disable=SC2086 # one answer per word
  kafka_answers "$accepted" $answer
  if kafka_job deliver; then fail "the job succeeded although the tools of Kafka answered $answer"; fi
  [ ! -e "$A/patch" ] || fail "the job wrote a password into the Secret although the tools of Kafka answered $answer"
  grep -qE "the alteration of the user att_demo failed|the user att_demo did not get its rules" "$A/out" || fail "the log of the job does not say which step failed: $(cat "$A/out")"
  nowhere "$(kafka_altered)"
done
# The new password is refused through the Service: nothing is written.
kafka_answers "$refused" OK OK
if kafka_job deliver; then fail "the job succeeded although the kafka refuses the new password"; fi
[ ! -e "$A/patch" ] || fail "the job wrote a password that does not work on the kafka into the Secret"
nowhere "$(kafka_altered)"

# The end: the rules first, without which an open connection can do nothing, then the credential. The removal of
# a credential that does not exist fails, and the user then has none to show: it is dropped.
ended="$(printf '%s\n' "kafka-acls.sh $local_tool --remove --force $of_user" "kafka-configs.sh $local_tool --alter $credential --delete-config SCRAM-SHA-512")"
shown="kafka-configs.sh $local_tool --describe $credential"
kafka_answers "$accepted" OK OK
kafka_job end || fail "the end of an attachment to a kafka failed: $(cat "$A/out")"
[ "$(sed 1d "$A/calls")" = "$ended" ] || fail "the end does not remove the rules of the user att_demo, then its credential: $(cat "$A/calls")"
nowhere
kafka_answers "$accepted" OK FAIL OK
kafka_job end || fail "the end of an attachment whose user the kafka does not have failed: $(cat "$A/out")"
[ "$(sed 1d "$A/calls")" = "$ended"$'\n'"$shown" ] || fail "the end does not ask whether the user att_demo is left when its removal failed: $(cat "$A/calls")"
# A tool that fails, a credential that stays, no answer: the user is not counted as dropped.
for answer in "FAIL" "OK FAIL FAIL" "OK FAIL SCRAM"; do
  # shellcheck disable=SC2086 # one answer per word
  kafka_answers "$accepted" $answer
  if kafka_job end; then fail "the end of an attachment succeeded although the tools of Kafka answered $answer"; fi
  grep -q "the user att_demo could not be dropped" "$A/out" || fail "the log of the job does not say that the user stays: $(cat "$A/out")"
done
# One job at a time has a tool in the pod, whose memory has no place for more: another one waits, then fails, and nothing is touched.
secret 3 "$old"
kafka_answers "$accepted" OK OK
exec 8>"$LOCK"
flock -n 8 || fail "a job of a kafka that ended keeps the lock"
for action in deliver end; do
  if kafka_job "$action" 8>&-; then fail "two jobs run the tools of Kafka in the pod at the same time: $action"; fi
  if grep -q '^kafka-' "$A/calls"; then fail "a job of a kafka runs a tool while another one has the lock: $action"; fi
  grep -q "the jobs of other attachments kept the service busy" "$A/out" || fail "the log of a job does not say that another one kept the kafka busy: $(cat "$A/out")"
done
exec 8>&-
# What the job asks of the file of a kind without the pod: no address with a password.
[ -z "$(printf %s "$old" | sh platform/attachment/files/kafka.sh url att_demo kafka.a2p-kafka-orders.svc)" ] || fail "a kafka has a url"
[ "$(sh platform/attachment/files/kafka.sh port)" = 9092 ] || fail "the Secret of an attachment to a kafka does not get the port 9092"
# A name is a part of a setting: one with another character is no name of an attachment, nor is a user that no
# attachment made. A password that the job did not make is no part of a setting. Nothing is asked.
: >"$A/calls"
for user in 'att_x"y' "att_x'y" 'att_x;y' 'att_x=y' 'att_x y' 'att_*' ANONYMOUS; do
  if printf %s "$old" | PATH="$A/bin:$PATH" sh platform/attachment/files/kafka.sh alter "$user" >/dev/null 2>&1 ||
    PATH="$A/bin:$PATH" sh platform/attachment/files/kafka.sh drop "$user" >/dev/null 2>&1 || [ -s "$A/calls" ]; then
    fail "the commands of a kafka take $user for the user of an attachment"
  fi
done
[ "$(printf 'x" y="z' | PATH="$A/bin:$PATH" sh platform/attachment/files/kafka.sh login att_demo kafka.a2p-kafka-orders.svc)" = refused ] && [ ! -s "$A/calls" ] ||
  fail "the commands of a kafka try a password that the job did not make"

# A runner is of the project root/a2p, and scripts/gitlab.sh makes it: one of the instance takes the jobs of every project.
if grep -rqE '^kind: Runner$' platform; then fail "platform/ has a runner that is not of a project"; fi

# An agent's request that fails must not hold `up`.
waited="$(scripts/platform.sh waited)"
# Of everything that Crossplane makes in GitLab, another GitLab gives the number to something else.
forgotten="$(sed -nE 's/^kinds="(.*)"$/\1/p' scripts/gitlab.sh)"
made="$(awk '/^apiVersion: .*\.gitlab\.m\.crossplane\.io\// {split($2, api, "/"); getline; print tolower($2) "s." api[1]}' platform/*/*.yaml | sort -u)"
[ "$made" = "$(tr ' ' '\n' <<<"$forgotten" | sort -u)" ] || fail "scripts/gitlab.sh forgets the numbers of $forgotten, but platform/ has $made"
grep -qx gitlab-groups <<<"$waited" || fail "scripts/platform.sh up does not wait for gitlab-groups"
if grep -xE 'a2p-(caches|groups|redis|postgresql|mysql|rabbitmq|kafka|attachments|placement-.*)' <<<"$waited"; then fail "scripts/platform.sh up waits for what agents requested"; fi
# `down` lets the requested groups go while their provider still runs.
grep -qE '^ +for app in "\$\{requested\[@\]\}" .*gitlab-provider; do$' scripts/platform.sh ||
  fail "scripts/platform.sh down does not remove what agents requested before gitlab-provider"
if grep -rq 'argocd.argoproj.io/sync-wave' platform/a2p-groups platform/a2p-caches platform/a2p-redis platform/a2p-postgresql platform/a2p-mysql platform/a2p-rabbitmq platform/a2p-kafka platform/a2p-attachments capacity; then
  fail "a sync wave among the requests: one that fails would hold up the others"
fi
# up and down, with stand-ins for the cluster and the other scripts.
mkdir "$tmp/bin" "$tmp/scripts"
cp scripts/platform.sh "$tmp/scripts/"
ln -s "$PWD/platform" "$PWD/.gitlab-ci.yml" "$tmp/"
echo "gitdir: $(git rev-parse --absolute-git-dir)" >"$tmp/.git" # it has the charts that are listed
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
  # An attachment that does not end keeps its parent, until its finalizers are taken off.
  *"delete application a2p-attachments "*) [ ! -s "$T/left" ] ;;
  *"get application a2p-placement-local-b "*) echo application.argoproj.io/a2p-placement-local-b ;;
  # Those of a placement end when they are named, unless one is stuck.
  *"delete application.argoproj.io/a2p-att-"*) if grep -q stuck "$T/placed"; then exit 1; fi; : >"$T/placed" ;;
  *"get applications.argoproj.io -o json"*) cat "$T/sources" ;;
  *"get applications -o name"*) printf 'application.argoproj.io/%s\n' platform a2p-attachments a2p-redis; cat "$T/left" "$T/placed" ;;
  *"patch application.argoproj.io/a2p-att-"*) sed -i "\,^$4\$,d" "$T/left" "$T/placed" ;;
  *"get application "*sync.revision*) echo "Synced/Healthy http://gitlab.gitlab.svc/root/a2p.git main $(head -1 "$T/revisions")"; sed -i '1{$!d}' "$T/revisions" ;;
esac
SH
printf '#!/bin/sh\necho "docker $*" >>"$T/calls"; case "$*" in *State.Running*) echo true ;; *IPAddress*) echo 192.0.2.2 ;; port*) echo 127.0.0.1:5000 ;; esac\n' >"$tmp/bin/docker"
printf '#!/bin/sh\n' | tee "$tmp/bin/curl" "$tmp/bin/sleep" "$tmp/bin/pkill" >"$tmp/scripts/kind.sh"
printf '#!/bin/sh\necho "gitlab.sh $*" >>"$T/calls"; [ "$1" != main ] || echo new; [ ! -e "$T/fail-$1" ]\n' >"$tmp/scripts/gitlab.sh"
printf '#!/bin/sh\necho "database.sh $*" >>"$T/calls"; [ ! -e "$T/fail-database" ]\n' >"$tmp/scripts/database.sh"
printf '#!/bin/sh\necho "a2p.sh $*" >>"$T/calls"; [ ! -e "$T/fail-a2p" ]\n' >"$tmp/scripts/a2p.sh"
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
  echo '{"items": [{"metadata": {"name": "a2p-redis-orders"}, "spec": {"source": {"path": "platform/redis"}}}, {"metadata": {"name": "own"}, "spec": {"sources": []}}]}' >"$tmp/sources"
  : >"$tmp/left"
  : >"$tmp/placed"
}

reset
mkdir -p "$tmp/state/a2p"
echo 'platform: up failed' >"$tmp/state/a2p/platform.log"
printf 'old\nold\nnew\n' >"$tmp/revisions"
platform up || fail "up: $(tail -3 "$tmp/out")"
if called "apply -f $tmp/scripts/../platform/gitlab"; then fail "up applied GitLab's manifests over a GitLab that exists"; fi
[ "$(grep -c 'get application platform ' "$tmp/calls")" = 3 ] || fail "up took the comparison with a former commit for that of GitLab's main"
[ "$(line "get application a2p-database ")" -lt "$(line "a2p.sh cluster")" ] && [ "$(line "a2p.sh cluster")" -lt "$(line "get application a2p-server ")" ] ||
  fail "up does not make the Secrets of a2p's servers between the database and them"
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
# The job that ends an attachment drops a user in its service: the attachments go first, and get three minutes.
[ "$(line "delete application a2p-attachments --ignore-not-found --timeout=180s")" -lt "$(line "delete application a2p-redis ")" ] &&
  [ "$(line "delete application a2p-attachments --ignore-not-found --timeout=180s")" -lt "$(line "delete application a2p-postgresql ")" ] &&
  [ "$(line "delete application a2p-attachments --ignore-not-found --timeout=180s")" -lt "$(line "delete application a2p-mysql ")" ] &&
  [ "$(line "delete application a2p-attachments --ignore-not-found --timeout=180s")" -lt "$(line "delete application a2p-rabbitmq ")" ] &&
  [ "$(line "delete application a2p-attachments --ignore-not-found --timeout=180s")" -lt "$(line "delete application a2p-kafka ")" ] ||
  fail "down does not give the attachments three minutes to end before it removes a redis, a postgresql, a mysql, a rabbitmq or a kafka"
if called "patch application.argoproj.io/"; then fail "down took the finalizers off an Application although the attachments ended"; fi
# An attachment of a placement has the parent of its service, which is stopped, not removed, before it.
for placed in tiny stuck; do
  reset
  echo "application.argoproj.io/a2p-att-$placed" >"$tmp/placed"
  platform down || fail "down with an attachment in a placement: $(tail -3 "$tmp/out")"
  if called "patch application a2p-placement-local "; then fail "down stops a placement that the cluster does not have"; fi
  [ "$(line 'patch application a2p-placement-local-b --type merge --patch {"operation":null,"spec":{"syncPolicy":null}}')" -lt "$(line "delete application.argoproj.io/a2p-att-$placed ")" ] &&
    [ "$(line "delete application.argoproj.io/a2p-att-$placed ")" -lt "$(line "delete application a2p-placement-local-b ")" ] ||
    fail "down does not end the attachments of a placement before it removes their services"
  [ "$(grep -c "patch application.argoproj.io/a2p-att-" "$tmp/calls")" = "$([ "$placed" = tiny ] && echo 0 || echo 1)" ] ||
    fail "down does not let the attachment $placed of a placement go as it should"
done
# Those that are left go without their job, by name, and nothing else does.
reset
printf 'application.argoproj.io/%s\n' a2p-att-stuck a2p-att-other >"$tmp/left"
platform down || fail "down with attachments that do not end: $(tail -3 "$tmp/out")"
for left in stuck other; do
  grep -qx "the attachment $left did not end: it is removed without the job that drops its user" "$tmp/out" ||
    fail "down does not name the attachment $left, which it removed without its job"
  called "patch application.argoproj.io/a2p-att-$left --type merge --patch {\"metadata\":{\"finalizers\":null}}" ||
    fail "down left the attachment $left, which cannot end, with its finalizers"
done
[ "$(grep -c 'patch application.argoproj.io/' "$tmp/calls")" = 2 ] || fail "down took the finalizers off something else than the attachments that were left"
[ "$(line "patch application.argoproj.io/a2p-att-stuck")" -lt "$(line "delete application a2p-redis ")" ] &&
  [ "$(grep -c 'delete application a2p-attachments ' "$tmp/calls")" = 2 ] ||
  fail "down did not end the attachments before it removed a redis"
for case in "the database could not be saved" "the backup failed" "GitLab's Deployment is missing" "the cluster did not answer"; do
  reset
  case "$case" in *database*) touch "$tmp/fail-database" ;; *) touch "$tmp/fail-backup" ;; esac
  case "$case" in *Deployment*) : >"$tmp/deployment" ;; *cluster*) touch "$tmp/down" ;; esac
  if platform down || called delete; then fail "down removed something although $case"; fi
done
# With its Application, Crossplane would delete it in the cloud too.
for cloud in aws gcp; do
  reset
  echo '{"items": [{"metadata": {"name": "a2p-acc-encoder"}, "spec": {"source": {"path": "platform/access-'$cloud'"}}}]}' >"$tmp/sources"
  if platform down --no-backup || called delete; then fail "down removed something although a Capacity in $cloud lives"; fi
  grep -qx a2p-acc-encoder "$tmp/out" || fail "down does not name the Capacity in $cloud: $(tail -3 "$tmp/out")"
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
