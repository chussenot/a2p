#!/usr/bin/env bash
# Self-test of what makes Capacities in an account of AWS with Crossplane, without a cluster and without AWS: the charts
# platform/{object-storage,access,placement}-aws, their jobs, the provider, and scripts/placement.sh. It says nothing of what AWS
# makes of them.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "placement_test: $*" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
objects() { KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json | jq -s 'map(del(.metadata.annotations.test))'; }

# The placement of the Terraform tests and that of the recorded objects, in a copy: the real issuer of a placement is its own.
cp -R platform/access-aws "$tmp/access-aws"
cp -R platform/object-storage-aws "$tmp/object-storage-aws" # the links of the other point into it
echo https://oidc.example.com/id/a2p >"$tmp/access-aws/files/issuers/aws-dev-eu"
echo https://oidc.example.com/a2p >"$tmp/access-aws/files/issuers/aws-eu"
storage() { helm template x platform/object-storage-aws --set-string "$1" --set "expireNoncurrentDays=${2:-30}"; }
access() { helm template x "$tmp/access-aws" --set-string "$1" 2> >(grep -v 'found symbolic link' >&2); }

# The same requests as those of terraform/tests/aws/, and the same answers.
uid=cap-3f9a1c20b7e400000000000000000000 owner=agt-0123456789abcdef0123456789abcdef grant=cap-77b0e4159c2d00000000000000000000
stems="uid=$uid,name=stems,owner=$owner,plan=standard,placement=aws-dev-eu,account=111122223333,region=eu-west-1"
encoder="uid=$grant,name=encoder,owner=$owner,placement=aws-dev-eu,account=111122223333,service=stems,serviceUid=$uid,namespace=team-a,serviceAccount=encoder"
rendered="$(storage "$stems" | objects)" || fail "platform/object-storage-aws does not render"
jq -e --arg uid "$uid" --arg owner "$owner" '
  def of($kind): map(select(.kind == $kind))[0];
  map(select(.apiVersion == "s3.aws.m.upbound.io/v1beta1")) as $managed |
  ($managed | map(.kind) | sort) == ["Bucket", "BucketLifecycleConfiguration", "BucketOwnershipControls", "BucketPublicAccessBlock",
    "BucketServerSideEncryptionConfiguration", "BucketVersioning"] and length == 9 and
  all($managed[]; .metadata == {name: "a2p-os-stems", namespace: "a2p-place-aws-dev-eu", finalizers: ["finalizer.managedresource.crossplane.io"], annotations: {
      "crossplane.io/external-name": "a2p-os-stems-3f9a1c20b7e4", "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"}} and
    .spec.providerConfigRef == {kind: "ProviderConfig", name: "place"} and .spec.forProvider.region == "eu-west-1" and
    # Only the bucket is deleted: its settings protect it as long as it is there. And nothing is filled in that Git does not say.
    .spec.managementPolicies == ["Observe", "Create", "Update"] + (if .kind == "Bucket" then ["Delete"] else [] end)) and
  all($managed[] | select(.kind != "Bucket"); .spec.forProvider.bucket == "a2p-os-stems-3f9a1c20b7e4") and
  # Without forceDestroy: S3 refuses to delete what has an object.
  ($managed | of("Bucket").spec.forProvider) == {region: "eu-west-1", tags: {"a2p:uid": $uid, "a2p:owner": $owner, "a2p:capacity": "object-storage.stems",
    "a2p:placement": "aws-dev-eu", "managed-by": "crossplane"}} and
  ($managed | of("BucketLifecycleConfiguration").spec.forProvider.rule) == [{id: "a2p", status: "Enabled", filter: [{}],
    noncurrentVersionExpiration: [{noncurrentDays: 30}], expiration: [{expiredObjectDeleteMarker: true}], abortIncompleteMultipartUpload: [{daysAfterInitiation: 7}]}]
' <<<"$rendered" >/dev/null || fail "a storage is not what platform/object-storage-aws promises"
for role in read-only read-write; do
  rendered="$(access "$encoder,role=$role" | objects)" || fail "platform/access-aws does not render"
  jq -e --arg uid "$grant" --arg owner "$owner" --slurpfile trust terraform/tests/aws/access/1/trust.json --slurpfile rights "terraform/tests/aws/access/1/$role.json" '
    map(select(.apiVersion == "iam.aws.m.upbound.io/v1beta1")) as [$role, $policy] |
    length == 5 and $role.kind == "Role" and $policy.kind == "RolePolicy" and
    all($role, $policy; .metadata.name == "a2p-acc-encoder" and .metadata.namespace == "a2p-place-aws-dev-eu" and .metadata.finalizers == ["finalizer.managedresource.crossplane.io"] and
      .spec.managementPolicies == ["Observe", "Create", "Update", "Delete"] and .spec.providerConfigRef == {kind: "ProviderConfig", name: "place"}) and
    $role.metadata.annotations["crossplane.io/external-name"] == "a2p-acc-encoder-77b0e4159c2d" and $policy.metadata.annotations["crossplane.io/external-name"] == "a2p" and
    ($role.spec.forProvider | del(.assumeRolePolicy)) == {path: "/a2p/aws-dev-eu/", permissionsBoundary: "arn:aws:iam::111122223333:policy/a2p-boundary",
      maxSessionDuration: 3600, forceDetachPolicies: true,
      tags: {"a2p:uid": $uid, "a2p:owner": $owner, "a2p:capacity": "access.encoder", "a2p:placement": "aws-dev-eu", "managed-by": "crossplane"}} and
    ($role.spec.forProvider.assumeRolePolicy | fromjson) == $trust[0] and
    $policy.spec.forProvider.role == "a2p-acc-encoder-77b0e4159c2d" and ($policy.spec.forProvider.policy | fromjson) == $rights[0]
  ' <<<"$rendered" >/dev/null || fail "an access $role is not what platform/access-aws promises, or not that of terraform/tests/aws/access"
done

# What the module crossplane-aws looks for is in its recorded objects, and the charts say the same: only the ids were shorter
# when they were recorded, and Crossplane writes an empty filter in another way.
recorded() {
  jq -S 'map({key: .kind, value: .spec.forProvider}) | from_entries | walk(if type == "string" then
      (if startswith("{") then fromjson else . end | if type == "string" then sub("^cap-(?<digit>[0-9])[0-9]{20}$"; "cap-" + .digit * 32) else . end) else . end) |
    if .BucketLifecycleConfiguration then .BucketLifecycleConfiguration.rule[0].filter = [{}] else . end' "internal/runplane/crossplane/testdata/$1.json"
}
said() { jq -S 'map(select(.apiVersion | test("aws"))) | map({key: .kind, value: .spec.forProvider}) | from_entries | walk(if type == "string" and startswith("{") then fromjson else . end)'; }
ones="cap-$(printf '1%.0s' {1..32})" twos="cap-$(printf '2%.0s' {1..32})"
where=owner=alice,placement=aws-eu,account=123456789012
diff <(recorded working-storage) <(storage "uid=$ones,name=shop,plan=standard,region=eu-west-1,$where" | objects | said) >&2 ||
  fail "platform/object-storage-aws says something else than the objects that internal/runplane/crossplane compares with"
diff <(recorded working-access) <(access "uid=$twos,name=web,$where,service=shop,serviceUid=$ones,namespace=team-a,serviceAccount=shop,role=read-only" | objects | said) >&2 ||
  fail "platform/access-aws says something else than the objects that internal/runplane/crossplane compares with"

# A value that is missing makes nothing, rather than something else.
for missing in uid name owner placement account region expireNoncurrentDays; do
  days=30
  [ "$missing" != expireNoncurrentDays ] || days=null
  if storage "$(tr , '\n' <<<"$stems" | grep -v "^$missing=" | paste -sd,)" "$days" >/dev/null 2>&1; then fail "a storage renders without $missing"; fi
done
for missing in uid name owner placement account service serviceUid namespace serviceAccount role; do
  if access "$(tr , '\n' <<<"$encoder,role=read-only" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then fail "an access renders without $missing"; fi
done
if access "$encoder,role=admin" >/dev/null 2>&1; then fail "an access renders for a role that a2p does not know"; fi
if helm template x platform/access-aws --set-string "$encoder,role=read-only" >/dev/null 2>&1; then fail "an access renders for a placement whose issuer the chart does not have"; fi

# The three jobs of both charts: in the namespace from which no role can be taken, with what the file says as their environment.
attach_image="$(awk '$1 == "image:" {print $2}' platform/attachment/values.yaml)"
for chart in object-storage access; do
  if [ "$chart" = access ]; then rendered="$(access "$encoder,role=read-only" | objects)"; id="$grant"; else rendered="$(storage "$stems" | objects)"; id="$uid"; fi
  jq -e --arg uid "$id" --arg owner "$owner" --arg kind "$chart" --arg image "$attach_image" --rawfile script platform/object-storage-aws/files/record.sh '
    map(select(.kind == "Job")) as $jobs |
    ($jobs | map([.metadata.name, .metadata.namespace, .metadata.annotations["argocd.argoproj.io/hook"]]) | sort) ==
      ([["begin", "PreSync"], ["end", "PostDelete"], ["made", "Sync"]] | map(["a2p-\(.[0])-\($uid)", "a2p-jobs-aws-dev-eu", .[1]])) and
    all($jobs[]; (.metadata.name | split("-")[1]) as $command | .metadata.annotations["argocd.argoproj.io/hook-delete-policy"] == "BeforeHookCreation,HookSucceeded" and
      (.spec | del(.template)) == {backoffLimit: 0, activeDeadlineSeconds: 120} and
      (.spec.template.spec | del(.containers)) == {serviceAccountName: "record", restartPolicy: "Never",
        securityContext: {runAsNonRoot: true, runAsUser: 65534, seccompProfile: {type: "RuntimeDefault"}}} and
      (.spec.template.spec.containers | length) == 1 and (.spec.template.spec.containers[0] |
        del(.command, .env) == {name: "record", image: $image, imagePullPolicy: "IfNotPresent", resources: {requests: {cpu: "10m", memory: "64Mi"}, limits: {memory: "64Mi"}},
          securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}}} and
        .command[:5] == ["sh", "-c", $script, "record.sh", $command] and
        .command[5:] == (if $kind == "access" then ["roles", "rolepolicies"] | map("\(.).iam.aws.m.upbound.io/a2p-acc-encoder") else
          ["buckets", "bucketownershipcontrols", "bucketpublicaccessblocks", "bucketserversideencryptionconfigurations", "bucketversionings", "bucketlifecycleconfigurations"] |
          map("\(.).s3.aws.m.upbound.io/a2p-os-stems") end) and
        (.env | from_entries) == ({KIND: $kind, NAME: (if $kind == "access" then "encoder" else "stems" end), OWNER: $owner, CAPACITY: $uid, PLACEMENT: "aws-dev-eu", ACCOUNT: "111122223333"} +
          if $kind == "access" then {SERVICE: "stems", SERVICE_UID: "cap-3f9a1c20b7e400000000000000000000", NAMESPACE: "team-a"} else {} end)))
  ' <<<"$rendered" >/dev/null || fail "the jobs of $chart-aws are not three, with a deadline, without rights in the namespace of the placement, or look at something else"
done

# The script of these jobs, with a stand-in for kubectl. $R/has is what the ConfigMaps say, $R/owner whose the namespace is,
# $R/role that of the placement, $R/finalizers those of a managed resource.
R="$tmp/record"
mkdir -p "$R/bin" "$R/has"
cat >"$R/bin/kubectl" <<'KUBECTL'
#!/usr/bin/env bash
echo "$*" >>"$R/calls"
case "$*" in
  "get configmap "*) [ ! -e "$R/broken" ] || exit 1; cat "$R/has/$3" 2>/dev/null || true ;; # nothing, as with --ignore-not-found
  *"get providerconfigs.aws.m.upbound.io place "*) cat "$R/role" ;;
  "get namespace "*) cat "$R/owner" ;;
  *"jsonpath={.metadata.finalizers}") cat "$R/finalizers" ;;
esac
KUBECTL
printf '#!/bin/sh\ntouch "$R/slept"\ncat "$R/later" >"$R/finalizers"\n' >"$R/bin/sleep"
chmod +x "$R/bin/kubectl" "$R/bin/sleep"
echo "[\"finalizer.managedresource.crossplane.io\"]" >"$R/later"
# job COMMAND STATE [NAME=VALUE...]: runs it when the ConfigMap says so. What it wrote is in $R/wrote.
job() {
  local command="$1" state="$2"
  shift 2
  rm -f "$R/calls" "$R/slept"
  [ -z "$state" ] || printf %s "$state" >"$R/has/a2p-$grant"
  [ -n "$state" ] || rm -f "$R/has/a2p-$grant"
  if env R="$R" PATH="$R/bin:$PATH" KIND=access NAME=encoder OWNER=alice CAPACITY="$grant" PLACEMENT=aws-eu ACCOUNT=123456789012 \
    SERVICE=stems SERVICE_UID="$uid" NAMESPACE=team "$@" sh platform/object-storage-aws/files/record.sh "$command" roles.x/a rolepolicies.x/a >"$R/out" 2>&1; then status=0; else status=1; fi
  { grep -E '^(create|patch|delete)' "$R/calls" || true; } >"$R/wrote"
  return "$status"
}
printf 'arn:aws:iam::123456789012:role/a2p-crossplane' >"$R/role"
printf alice >"$R/owner"
printf 'object-storage/stems/alice/made' >"$R/has/a2p-$uid"
cp "$R/later" "$R/finalizers"
made=access/encoder/alice/made ended=access/encoder/alice/ended
for state in "" "$made"; do
  job begin "$state" && [ ! -s "$R/wrote" ] || fail "an access of its owner does not begin after '$state': $(cat "$R/out")"
done
# refused WHAT COMMAND STATE [NAME=VALUE...]: the job ends with an error, and nothing was written.
refused() {
  local what="$1"
  shift
  if job "$@"; then fail "$what is not refused"; fi
  [ ! -s "$R/wrote" ] || fail "$what: something was written: $(cat "$R/wrote")"
}
refused "a Capacity that has ended" begin "$ended"
refused "a file with another owner" begin "$made" OWNER=bob
refused "a file with the id of another Capacity" begin object-storage/encoder/alice/made
refused "a role of another account" begin "" ACCOUNT=999999999999
refused "an access to a storage of somebody else" begin "" OWNER=bob
refused "an access to a storage with another name" begin "" SERVICE=other
refused "an access to a storage that this cluster never had" begin "" SERVICE_UID=cap-0
printf 'object-storage/stems/alice/ended' >"$R/has/a2p-$uid"
refused "an access to a storage that has ended" begin ""
printf 'object-storage/stems/alice/made' >"$R/has/a2p-$uid"
printf bob >"$R/owner"
refused "an access for the namespace of somebody else" begin ""
printf alice >"$R/owner"
touch "$R/broken"
for command in begin made end; do refused "$command, with a cluster that does not answer," "$command" ""; done
rm "$R/broken"
# It is written down once everything is there, with the finalizer that keeps it until AWS has deleted it.
job made "" && [ "$(cat "$R/wrote")" = "create configmap a2p-$grant --from-literal=kind=access --from-literal=name=encoder --from-literal=owner=alice --from-literal=state=made" ] ||
  fail "what was made is not written down: $(cat "$R/out" "$R/wrote")"
[ ! -e "$R/slept" ] || fail "the job waits although everything is there"
: >"$R/finalizers"
job made "" && [ -e "$R/slept" ] || fail "the job does not wait for the finalizers"
job made "$made" && [ ! -s "$R/wrote" ] || fail "what was made is written down again"
# The end: only of what this cluster made, and never with a role that would not find it.
job end "$made" && [ "$(cat "$R/wrote")" = "patch configmap a2p-$grant --type merge --patch {\"data\":{\"state\":\"ended\"}}" ] || fail "an end is not written down: $(cat "$R/out" "$R/wrote")"
for state in "" "$ended"; do job end "$state" && [ ! -s "$R/wrote" ] || fail "an end is written down for '$state'"; done
job end "$made" ACCOUNT=999999999999 || fail "the end with a role of another account keeps the Application for ever"
sed 's/^patch configmap [^ ]* --type merge --patch //' "$R/wrote" | jq -se '. == [{data: {refused: "the placement aws-eu has the role arn:aws:iam::123456789012:role/a2p-crossplane, and the file says the account 999999999999"}}]' >/dev/null ||
  fail "the end with a role of another account is not told apart: $(cat "$R/wrote")"
job end "" ACCOUNT=999999999999 && [ ! -s "$R/wrote" ] || fail "something is written of a Capacity that this cluster never had"
refused "the end of a file with another owner" end "$made" OWNER=bob

# What a placement gives, compared whole: the providers get the token, the server and the jobs read, and nothing runs.
rendered="$(helm template x platform/placement-aws --set placement=aws-eu --set-string account=123456789012 | objects)" || fail "platform/placement-aws does not render"
jq -e '
  def named($kind; $name): map(select(.kind == $kind and .metadata.name == $name))[0];
  def role($name; $namespace): map(select(.kind == "Role" and .metadata.name == $name and .metadata.namespace == $namespace))[0].rules;
  def subjects($name; $namespace): map(select(.kind == "RoleBinding" and .metadata.name == $name and .metadata.namespace == $namespace))[0] |
    select(.roleRef == {apiGroup: "rbac.authorization.k8s.io", kind: "Role", name: $name}) | .subjects | map("\(.kind) \(.namespace)/\(.name)");
  "a2p-place-aws-eu" as $place | "a2p-jobs-aws-eu" as $jobs |
  (map("\(.kind) \(.metadata.namespace // "") \(.metadata.name)") | sort) == ([
    "AppProject argocd a2p-aws-eu", "ClusterRole  \($jobs)", "ClusterRoleBinding  \($jobs)", "Namespace  \($jobs)", "Namespace  \($place)", "ProviderConfig \($place) place",
    "ResourceQuota \($place) nothing-runs", "ServiceAccount \($jobs) record", "ServiceAccount \($place) a2p-crossplane"] +
    (["Role", "RoleBinding"] | map("\(.) \($jobs) record", "\(.) \($jobs) server", "\(.) \($place) account", "\(.) \($place) provider", "\(.) \($place) reader")) | sort) and
  all(.[] | select(.kind == "Namespace"); .metadata.annotations == {"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}) and
  named("ResourceQuota"; "nothing-runs").spec == {hard: {pods: "0", "count/jobs.batch": "0", "count/secrets": "0"}} and
  named("ServiceAccount"; "a2p-crossplane").automountServiceAccountToken == false and
  named("ProviderConfig"; "place").spec == {credentials: {source: "WebIdentity", webIdentity: {roleARN: "arn:aws:iam::123456789012:role/a2p-crossplane",
    tokenConfig: {source: "ServiceAccount", serviceAccountRef: {name: "a2p-crossplane"}}}}} and
  role("provider"; $place) == [{apiGroups: [""], resources: ["serviceaccounts/token"], resourceNames: ["a2p-crossplane"], verbs: ["create"]}] and
  subjects("provider"; $place) == ["ServiceAccount crossplane-system/provider-aws-s3", "ServiceAccount crossplane-system/provider-aws-iam"] and
  (["ServiceAccount a2p/server", "ServiceAccount \($jobs)/record"] == subjects("reader"; $place)) and
  (role("reader"; $place) | all(.[]; .verbs == ["get"]) and (map(.apiGroups[0]) == ["iam.aws.m.upbound.io", "s3.aws.m.upbound.io"]) and
    (map(.resources[]) | sort) == ["bucketlifecycleconfigurations", "bucketownershipcontrols", "bucketpublicaccessblocks", "buckets",
      "bucketserversideencryptionconfigurations", "bucketversionings", "rolepolicies", "roles"]) and
  role("account"; $place) == [{apiGroups: ["aws.m.upbound.io"], resources: ["providerconfigs"], resourceNames: ["place"], verbs: ["get"]}] and
  subjects("account"; $place) == ["ServiceAccount \($jobs)/record"] and
  role("record"; $jobs) == [{apiGroups: [""], resources: ["configmaps"], verbs: ["get", "create", "patch"]}] and subjects("record"; $jobs) == ["ServiceAccount \($jobs)/record"] and
  role("server"; $jobs) == [{apiGroups: [""], resources: ["configmaps"], verbs: ["get"]}] and subjects("server"; $jobs) == ["ServiceAccount a2p/server"] and
  named("ClusterRole"; $jobs).rules == [{apiGroups: [""], resources: ["namespaces"], verbs: ["get"]}] and
  (named("ClusterRoleBinding"; $jobs) | .roleRef.name == $jobs and (.subjects | map("\(.namespace)/\(.name)")) == ["\($jobs)/record"]) and
  # No configuration of a provider, no Secret, nothing for the whole cluster, and nothing in another namespace.
  (named("AppProject"; "a2p-aws-eu").spec | .clusterResourceWhitelist == [] and .sourceRepos == ["http://gitlab.gitlab.svc/root/a2p.git"] and
    .destinations == (["", $place, $jobs] | map({server: "https://kubernetes.default.svc", namespace: .})) and
    (.namespaceResourceWhitelist | map("\(.group)/\(.kind)") | sort) == ["batch/Job", "iam.aws.m.upbound.io/Role", "iam.aws.m.upbound.io/RolePolicy",
      "s3.aws.m.upbound.io/Bucket", "s3.aws.m.upbound.io/BucketLifecycleConfiguration", "s3.aws.m.upbound.io/BucketOwnershipControls",
      "s3.aws.m.upbound.io/BucketPublicAccessBlock", "s3.aws.m.upbound.io/BucketServerSideEncryptionConfiguration", "s3.aws.m.upbound.io/BucketVersioning"])
' <<<"$rendered" >/dev/null || fail "platform/placement-aws gives more, or less, than the providers, the server and the jobs need"

# The providers: one version for the three, their ServiceAccounts by name, and only the kinds of the charts.
KUBECONFIG=/dev/null kubectl annotate --local -f platform/aws-provider test=1 -o json | jq -s -e --argjson kinds "$(jq '
    map(select(.kind == "Role" and .metadata.name == "reader"))[0].rules | map(.apiGroups[0] as $group | .resources[] | "\(.).\($group)") | sort' <<<"$rendered")" '
  map(select(.kind == "Provider")) as $providers | map(select(.kind == "DeploymentRuntimeConfig")) as $runtimes |
  ($providers | map(.spec.package) | sort | map(split(":")[0])) == (["iam", "s3"] | map("xpkg.crossplane.io/crossplane-contrib/provider-aws-\(.)")) + ["xpkg.crossplane.io/crossplane-contrib/provider-family-aws"] and
  ($providers | map(.spec.package | split(":")[1]) | unique | length) == 1 and
  # Crossplane gives the package that the two others need this name: with another one there would be two.
  any($providers[]; .metadata.name == "crossplane-contrib-provider-family-aws") and
  ($providers | map(.spec.runtimeConfigRef.name) | sort) == ($runtimes | map(.metadata.name) | sort) and
  all($runtimes[]; .metadata.name == .spec.serviceAccountTemplate.metadata.name) and
  (map(select(.kind == "ManagedResourceActivationPolicy"))[0].spec.activate | sort) == $kinds
' >/dev/null || fail "platform/aws-provider has other versions, other ServiceAccounts than platform/placement-aws gives rights to, or other kinds than the charts"
# Crossplane's chart would activate every kind of every provider.
helm template crossplane platform/crossplane --values <(awk '/^      valuesObject:/ {v = 1; next} v && !/^        / {exit} v {print substr($0, 9)}' platform/apps/crossplane.yaml) >"$tmp/crossplane"
if grep -q -- '- --activation$' "$tmp/crossplane"; then fail "platform/apps/crossplane.yaml lets Crossplane activate the kinds of its chart"; fi
# What the platform itself makes must stay among those that are active.
while read -r kind group; do
  grep -qx "    - ${kind,,}s.$group" platform/gitlab-provider/activation.yaml || fail "platform/gitlab-provider/activation.yaml does not activate $kind of $group"
done < <(awk '$1 == "apiVersion:" {split($2, v, "/")} $1 == "kind:" && v[1] ~ /gitlab\.m\.crossplane\.io$/ && $2 !~ /Config$/ {print $2, v[1]}' platform/gitlab-groups/*.yaml platform/gitlab-provider/*.yaml | sort -u)

# A placement, written into a copy of the repository.
# The providers are for those who have one: their packages are 850 MB.
if ! compgen -G 'platform/apps/placement-*.yaml' >/dev/null && [[ "$(scripts/platform.sh packages)" == *aws* ]]; then fail "a platform without a placement in AWS would install the providers"; fi
copy="$tmp/copy"
mkdir "$copy"
cp -R platform scripts capacity "$copy"
commit() { git -C "$copy" add -A && git -C "$copy" -c user.name=test -c user.email=test@example.com commit --quiet --no-verify -m "$1"; }
git -C "$copy" init --quiet
commit before
placement() { A2P_ROOT="$copy" scripts/placement.sh crossplane-aws of-the-test 123456789012 https://oidc.example.com/id/a2p >/dev/null || fail "scripts/placement.sh fails"; }
placement
[ "$(git -C "$copy" status --porcelain)" = "?? platform/access-aws/files/issuers/of-the-test" ] || fail "scripts/placement.sh writes a placement before a commit has its issuer: $(git -C "$copy" status --porcelain)"
commit issuer
placement
grep -qx "  parent.a2p-placement-of-the-test: a2p-of-the-test http://gitlab.gitlab.svc/root/a2p.git $(git -C "$copy" rev-parse HEAD) object-storage-aws access-aws" "$copy/platform/a2p/applications.yaml" ||
  fail "the admission policy does not know the new placement"
KUBECONFIG=/dev/null kubectl annotate --local -f "$copy/platform/a2p/applications.yaml" -f "$copy/platform/apps" test=1 -o json | jq -s -e '
  def app($name): map(select(.kind == "Application" and .metadata.name == $name))[0].spec;
  app("aws-provider").source.path == "platform/aws-provider" and app("placement-of-the-test").source.path == "platform/placement-aws" and
  app("placement-of-the-test").source.helm.valuesObject == {placement: "of-the-test", account: "123456789012"} and
  (app("a2p-placement-of-the-test") | .project == "a2p-requests" and .source.path == "capacity/crossplane-aws/of-the-test" and .syncPolicy.automated == {prune: true, selfHeal: true, allowEmpty: true})
' >/dev/null || fail "scripts/placement.sh writes other Applications than those of a placement"
[ "$("$copy/scripts/platform.sh" packages | grep -c 'provider-.*aws')" = 3 ] || fail "scripts/platform.sh does not serve the packages of AWS on a platform with a placement there"
for wrong in "local 123456789012 https://x.example" "of-the-test 123456789012 https://x.example" "Aws 123456789012 https://x.example" "aws-us 12345 https://x.example" "aws-us 123456789012 http://x.example" "aws-us 123456789012"; do
  # shellcheck disable=SC2086 # one argument per word
  if A2P_ROOT="$copy" scripts/placement.sh crossplane-aws $wrong >/dev/null 2>&1; then fail "scripts/placement.sh takes $wrong"; fi
done
[ ! -e "$copy/platform/apps/a2p-placement-aws-us.yaml" ] || fail "scripts/placement.sh wrote something of a placement that it refused"

echo "placement_test: ok"
