#!/usr/bin/env bash
# Self-test of what makes Capacities in an account of AWS or a project of Google Cloud with Crossplane, without a cluster and
# without a cloud: the charts platform/{object-storage,access,placement}-{aws,gcp}, their jobs, the providers, and
# scripts/placement.sh. It says nothing of what a cloud makes of them.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "placement_test: $*" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
objects() { KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json | jq -s 'map(del(.metadata.annotations.test))'; }

# The placement of the Terraform tests and that of the recorded objects, in a copy: the real issuer of a placement is its own.
cp -R platform/access-aws "$tmp/access-aws"
cp -R platform/access-gcp "$tmp/access-gcp"
cp -R platform/object-storage-aws "$tmp/object-storage-aws" # the links of the others point into it
echo https://oidc.example.com/id/a2p >"$tmp/access-aws/files/issuers/aws-dev-eu"
echo https://oidc.example.com/a2p >"$tmp/access-aws/files/issuers/aws-eu"
storage() { helm template x platform/object-storage-aws --set-string "$1" --set "expireNoncurrentDays=${2:-30}"; }
quiet() { "$@" 2> >(grep -v 'found symbolic link' >&2); }
access() { quiet helm template x "$tmp/access-aws" --set-string "$1"; }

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

# The same for Google Cloud: the requests of terraform/tests/gcp/, and what terraform/modules/gcp/ makes of them.
pools=projects/123456789012/locations/global/workloadIdentityPools
echo "$pools/a2p-clusters" >"$tmp/access-gcp/files/pools/gcp-dev-eu"
echo "$pools/a2p-dev.svc.id.goog" >"$tmp/access-gcp/files/pools/gcp-gke"
echo projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads >"$tmp/access-gcp/files/pools/gcp-eu"
storage_on_gcp() { quiet helm template x platform/object-storage-gcp --set-string "$1" --set "expireNoncurrentDays=${2:-30},softDeleteDays=${3:-7}"; }
access_on_gcp() { quiet helm template x "$tmp/access-gcp" --set-string "$1"; }
google="owner=$owner,account=a2p-dev,number=123456789012"
stems_on_gcp="uid=$uid,name=stems,plan=standard,placement=gcp-dev-eu,region=europe-west1,$google"
encoder_on_gcp="uid=$grant,name=encoder,service=stems,serviceUid=$uid,namespace=team-a,serviceAccount=encoder,$google"
rendered="$(storage_on_gcp "$stems_on_gcp" | objects)" || fail "platform/object-storage-gcp does not render"
jq -e --arg uid "$uid" --arg owner "$owner" '
  map(select(.apiVersion | startswith("storage.gcp"))) as [$bucket] | length == 4 and $bucket.apiVersion == "storage.gcp.m.upbound.io/v1beta2" and $bucket.kind == "Bucket" and
  $bucket.metadata == {name: "a2p-os-stems", namespace: "a2p-place-gcp-dev-eu", finalizers: ["finalizer.managedresource.crossplane.io"], annotations: {
    "crossplane.io/external-name": "a2p-os-stems-3f9a1c20b7e4", "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"}} and
  # Without forceDestroy: the provider refuses to delete what has an object or a former version.
  $bucket.spec == {managementPolicies: ["Observe", "Create", "Update", "Delete"], providerConfigRef: {kind: "ProviderConfig", name: "place"}, forProvider: {
    project: "a2p-dev", location: "EUROPE-WEST1", forceDestroy: false, uniformBucketLevelAccess: true, publicAccessPrevention: "enforced",
    versioning: {enabled: true}, softDeletePolicy: {retentionDurationSeconds: 604800},
    lifecycleRule: [{action: {type: "Delete"}, condition: {daysSinceNoncurrentTime: 30, withState: "ARCHIVED"}}, {action: {type: "AbortIncompleteMultipartUpload"}, condition: {age: 7}}],
    labels: {"a2p-uid": $uid, "a2p-owner": $owner, "a2p-kind": "object-storage", "a2p-name": "stems", "a2p-placement": "gcp-dev-eu", "managed-by": "crossplane"}}}
' <<<"$rendered" >/dev/null || fail "a storage is not what platform/object-storage-gcp promises"
# Every setting that the root module states is in the chart, and no other: a setting added to one of them is missing in the other.
settings() { sed -nE '/^resource /,/^}/ s/^ +([a-z_]+) +(=|\{).*/\1/p; /^resource /,/^}/ s/^ +([a-z_]+) \{$/\1/p' "$1" | sort -u; }
diff <(settings terraform/modules/gcp/object-storage/1/main.tf | grep -vxE 'name|a2p-.*|managed-by') \
  <(jq -r 'map(select(.kind == "Bucket"))[0].spec.forProvider | del(.labels[]) | [paths | map(strings) | last // empty] | unique[] | gsub("(?<big>[A-Z])"; "_\(.big | ascii_downcase)")' <<<"$rendered" | sort -u) >&2 ||
  fail "platform/object-storage-gcp has other settings than terraform/modules/gcp/object-storage/1"
for case in "gcp-dev-eu read-only objectViewer a2p-clusters/subject/system:serviceaccount:a2p-ns-team-a:encoder" "gcp-gke read-write objectUser a2p-dev.svc.id.goog/subject/ns/a2p-ns-team-a/sa/encoder"; do
  read -r placement role right member <<<"$case"
  # The names, the member and the condition are those that the tests of the root module expect.
  for said in "roles/storage.$right" "principal://iam.googleapis.com/$pools/$member"; do
    grep -qF "\"$said\"" terraform/tests/gcp/access/1/plan.tftest.hcl || fail "the root module of an access gives something else than $said"
  done
  rendered="$(access_on_gcp "$encoder_on_gcp,placement=$placement,role=$role" | objects)" || fail "platform/access-gcp does not render"
  jq -e --arg uid "$grant" --arg owner "$owner" --arg place "a2p-place-$placement" --arg name "a2p-acc-encoder-$role" --arg role "roles/storage.$right" --arg member "principal://iam.googleapis.com/$pools/$member" '
    "resource.name.startsWith(\"projects/_/buckets/a2p-os-stems-3f9a1c20b7e4\")" as $expression |
    map(select(.apiVersion | startswith("storage.gcp"))) as [$one] | length == 4 and $one.apiVersion == "storage.gcp.m.upbound.io/v1beta1" and $one.kind == "BucketIAMMember" and
    # The name that the provider gives a grant, and the former role goes when the new one is there.
    $one.metadata == {name: $name, namespace: $place, finalizers: ["finalizer.managedresource.crossplane.io"], annotations: {
      "crossplane.io/external-name": "b/a2p-os-stems-3f9a1c20b7e4/\($role)/\($member)/\($uid)/\($owner)/\($expression)",
      "argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true,PruneLast=true"}} and
    $one.spec == {managementPolicies: ["Observe", "Create", "Update", "Delete"], providerConfigRef: {kind: "ProviderConfig", name: "place"}, forProvider: {
      bucket: "a2p-os-stems-3f9a1c20b7e4", role: $role, member: $member, condition: {title: $uid, description: $owner, expression: $expression}}}
  ' <<<"$rendered" >/dev/null || fail "an access $role is not what platform/access-gcp promises"
done
where=owner=alice,placement=gcp-eu,account=a2p-dev,number=210987654321
of_the_cloud() { jq -S 'map(select(.apiVersion | startswith("storage.gcp")) | {apiVersion, kind, name: .metadata.name, external: .metadata.annotations["crossplane.io/external-name"], spec})'; }
diff <(of_the_cloud <internal/runplane/crossplane/testdata/working-bucket.json) <(storage_on_gcp "uid=$ones,name=shop,plan=standard,region=europe-west1,$where" | objects | of_the_cloud) >&2 ||
  fail "platform/object-storage-gcp says something else than the objects that internal/runplane/crossplane compares with"
diff <(of_the_cloud <internal/runplane/crossplane/testdata/working-grant.json) <(access_on_gcp "uid=$twos,name=web,$where,service=shop,serviceUid=$ones,namespace=team-a,serviceAccount=shop,role=read-only" | objects | of_the_cloud) >&2 ||
  fail "platform/access-gcp says something else than the objects that internal/runplane/crossplane compares with"
for missing in uid name owner placement account number region; do
  if storage_on_gcp "$(tr , '\n' <<<"$stems_on_gcp" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then fail "a storage in Google Cloud renders without $missing"; fi
done
if storage_on_gcp "$stems_on_gcp" null >/dev/null 2>&1 || storage_on_gcp "$stems_on_gcp" 30 null >/dev/null 2>&1; then fail "a storage in Google Cloud renders without its days"; fi
for days in "0 7" "366 7" "30 0" "30 6" "30 91"; do
  read -r former deleted <<<"$days"
  if storage_on_gcp "$stems_on_gcp" "$former" "$deleted" >/dev/null 2>&1; then fail "a storage in Google Cloud renders with former versions for $former days and what was deleted for $deleted"; fi
done
for missing in uid name owner placement account number service serviceUid namespace serviceAccount role; do
  if access_on_gcp "$(tr , '\n' <<<"$encoder_on_gcp,placement=gcp-dev-eu,role=read-only" | grep -v "^$missing=" | paste -sd,)" >/dev/null 2>&1; then fail "an access in Google Cloud renders without $missing"; fi
done
if access_on_gcp "$encoder_on_gcp,placement=gcp-dev-eu,role=admin" >/dev/null 2>&1; then fail "an access in Google Cloud renders for a role that a2p does not know"; fi
if access_on_gcp "$encoder_on_gcp,placement=gcp-dev-eu,role=read-only,number=12345678901" >/dev/null 2>&1; then fail "an access in Google Cloud renders with the number of another project"; fi
# Google refuses a subject of more than 127 characters. The longest names that a2p takes, 40 and 63, would give 133.
long_on_gcp="${encoder_on_gcp/namespace=team-a,serviceAccount=encoder/namespace=$(printf 'n%.0s' {1..40}),serviceAccount=$(printf 'a%.0s' {1..57})}"
access_on_gcp "$long_on_gcp,placement=gcp-dev-eu,role=read-only" >/dev/null || fail "an access in Google Cloud does not render with a subject of 127 characters"
if access_on_gcp "${long_on_gcp/serviceAccount=/serviceAccount=a},placement=gcp-dev-eu,role=read-only" >/dev/null 2>&1; then fail "an access in Google Cloud renders with a subject of 128 characters"; fi
if access_on_gcp "$encoder_on_gcp,placement=gcp-other,role=read-only" >/dev/null 2>&1; then fail "an access renders for a placement whose pool the chart does not have"; fi

# The three jobs of the four charts: in the namespace from which no role can be taken, with what the file says as their environment.
attach_image="$(awk '$1 == "image:" {print $2}' platform/attachment/values.yaml)"
for chart in object-storage-aws access-aws object-storage-gcp access-gcp; do
  case "$chart" in
    object-storage-aws) rendered="$(storage "$stems" | objects)" id="$uid" ;;
    access-aws) rendered="$(access "$encoder,role=read-only" | objects)" id="$grant" ;;
    object-storage-gcp) rendered="$(storage_on_gcp "$stems_on_gcp" | objects)" id="$uid" ;;
    access-gcp) rendered="$(access_on_gcp "$encoder_on_gcp,placement=gcp-dev-eu,role=read-only" | objects)" id="$grant" ;;
  esac
  jq -e --arg uid "$id" --arg owner "$owner" --arg kind "${chart%-*}" --arg cloud "${chart##*-}" --arg image "$attach_image" --rawfile script platform/object-storage-aws/files/record.sh '
    map(select(.kind == "Job")) as $jobs |
    ($jobs | map([.metadata.name, .metadata.namespace, .metadata.annotations["argocd.argoproj.io/hook"]]) | sort) ==
      ([["begin", "PreSync"], ["end", "PostDelete"], ["made", "Sync"]] | map(["a2p-\(.[0])-\($uid)", "a2p-jobs-\($cloud)-dev-eu", .[1]])) and
    all($jobs[]; (.metadata.name | split("-")[1]) as $command | .metadata.annotations["argocd.argoproj.io/hook-delete-policy"] == "BeforeHookCreation,HookSucceeded" and
      (.spec | del(.template)) == {backoffLimit: 0, activeDeadlineSeconds: 120} and
      (.spec.template.spec | del(.containers)) == {serviceAccountName: "record", restartPolicy: "Never",
        securityContext: {runAsNonRoot: true, runAsUser: 65534, seccompProfile: {type: "RuntimeDefault"}}} and
      (.spec.template.spec.containers | length) == 1 and (.spec.template.spec.containers[0] |
        del(.command, .env) == {name: "record", image: $image, imagePullPolicy: "IfNotPresent", resources: {requests: {cpu: "10m", memory: "64Mi"}, limits: {memory: "64Mi"}},
          securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: ["ALL"]}}} and
        .command[:5] == ["sh", "-c", $script, "record.sh", $command] and
        .command[5:] == (if $cloud == "gcp" then
          [if $kind == "access" then "bucketiammembers.storage.gcp.m.upbound.io/a2p-acc-encoder-read-only" else "buckets.storage.gcp.m.upbound.io/a2p-os-stems" end] elif $kind == "access" then ["roles", "rolepolicies"] | map("\(.).iam.aws.m.upbound.io/a2p-acc-encoder") else
          ["buckets", "bucketownershipcontrols", "bucketpublicaccessblocks", "bucketserversideencryptionconfigurations", "bucketversionings", "bucketlifecycleconfigurations"] |
          map("\(.).s3.aws.m.upbound.io/a2p-os-stems") end) and
        (.env | from_entries) == ({KIND: $kind, NAME: (if $kind == "access" then "encoder" else "stems" end), OWNER: $owner, CAPACITY: $uid, PLACEMENT: "\($cloud)-dev-eu"} +
          (if $cloud == "gcp" then {ACCOUNT: "a2p-dev", NUMBER: "123456789012"} else {ACCOUNT: "111122223333"} end) +
          if $kind == "access" then {SERVICE: "stems", SERVICE_UID: "cap-3f9a1c20b7e400000000000000000000", NAMESPACE: "team-a"} else {} end)))
  ' <<<"$rendered" >/dev/null || fail "the jobs of $chart are not three, with a deadline, without rights in the namespace of the placement, or look at something else"
done

# The script of these jobs, with a stand-in for kubectl. $R/has is what the ConfigMaps say, $R/owner whose the namespace is,
# $R/role that of the placement, or $R/project, $R/finalizers those of a managed resource, $R/bucket what Google has.
R="$tmp/record"
mkdir -p "$R/bin" "$R/has"
cat >"$R/bin/kubectl" <<'KUBECTL'
#!/usr/bin/env bash
echo "$*" >>"$R/calls"
case "$*" in
  "get configmap "*) [ ! -e "$R/broken" ] || exit 1; cat "$R/has/$3" 2>/dev/null || true ;; # nothing, as with --ignore-not-found
  *"get providerconfigs.aws.m.upbound.io place "*) cat "$R/role" ;;
  *"get providerconfigs.gcp.m.upbound.io place "*) cat "$R/project" ;;
  "--namespace a2p-place-"*" get buckets.storage.gcp.m.upbound.io/a2p-os-stems --output"*) cat "$R/bucket" ;;
  "get namespace "*) cat "$R/owner" ;;
  *"jsonpath={.metadata.finalizers}") cat "$R/finalizers" ;;
esac
KUBECTL
printf '#!/bin/sh\ntouch "$R/slept"\ncat "$R/later" >"$R/finalizers"\ncat "$R/read" >"$R/bucket"\n' >"$R/bin/sleep"
chmod +x "$R/bin/kubectl" "$R/bin/sleep"
echo "[\"finalizer.managedresource.crossplane.io\"]" >"$R/later"
printf %s "123456789012/$uid" | tee "$R/bucket" >"$R/read"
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
# In Google Cloud, the project of the placement and the bucket itself are looked at.
printf a2p-dev >"$R/project"
on_gcp=(ACCOUNT=a2p-dev NUMBER=123456789012)
job begin "" "${on_gcp[@]}" && [ ! -s "$R/wrote" ] && [ ! -e "$R/slept" ] || fail "an access in Google Cloud does not begin: $(cat "$R/out")"
refused "a project of another placement" begin "" "${on_gcp[@]}" ACCOUNT=a2p-other
job end "$made" "${on_gcp[@]}" ACCOUNT=a2p-other && grep -q 'has the project a2p-dev, and the file says the account a2p-other' "$R/wrote" || fail "the end with another project is not told apart: $(cat "$R/wrote")"
for bucket in "999999999999/$uid" "123456789012/$grant" 123456789012/ "/$uid"; do
  printf %s "$bucket" >"$R/bucket"
  refused "an access to a bucket that is $bucket for Google" begin "" "${on_gcp[@]}"
done
job made "" "${on_gcp[@]}" && job end "$made" "${on_gcp[@]}" || fail "the bucket of another keeps an access from its end"
printf / >"$R/bucket"
job begin "" "${on_gcp[@]}" && [ -e "$R/slept" ] || fail "the job does not wait for what Google says of the bucket: $(cat "$R/out")"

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

# In Google Cloud: the same namespaces and rights, without the token that the providers of AWS ask for.
of_aws="$rendered"
rendered="$(quiet helm template x platform/placement-gcp --set placement=gcp-eu --set-string account=a2p-dev | objects)" || fail "platform/placement-gcp does not render"
jq -e --argjson aws "$(sed 's/aws-eu/gcp-eu/g; s/aws\.m\.upbound/gcp.m.upbound/g' <<<"$of_aws")" '
  def without: map(select(.kind != "ProviderConfig" and .metadata.name != "a2p-crossplane" and .metadata.name != "provider")) |
    map(if .metadata.name == "reader" and .kind == "Role" then del(.rules) elif .kind == "AppProject" then del(.spec.namespaceResourceWhitelist) else . end) | sort_by([.kind, .metadata.namespace, .metadata.name]);
  without == ($aws | without) and length == ($aws | length) - 3 and
  (map(select(.kind == "ProviderConfig")) | length == 1 and .[0].apiVersion == "gcp.m.upbound.io/v1beta1" and .[0].metadata.namespace == "a2p-place-gcp-eu" and .[0].metadata.name == "place" and
    .[0].spec == {projectID: "a2p-dev", credentials: {source: "Filesystem", fs: {path: "/var/run/a2p/gcp/gcp-eu.json"}}}) and
  (map(select(.kind == "Role" and .metadata.name == "reader"))[0].rules == [{apiGroups: ["storage.gcp.m.upbound.io"], resources: ["bucketiammembers", "buckets"], verbs: ["get"]}]) and
  (map(select(.kind == "AppProject"))[0].spec.namespaceResourceWhitelist | map("\(.group)/\(.kind)") | sort) == ["batch/Job", "storage.gcp.m.upbound.io/Bucket", "storage.gcp.m.upbound.io/BucketIAMMember"]
' <<<"$rendered" >/dev/null || fail "platform/placement-gcp gives more, or less, than the provider, the server and the jobs need"
# Its provider: a fixed version and name, the token and the files of the placements, no Secret, and only the kinds of the charts.
provided="$(KUBECONFIG=/dev/null kubectl annotate --local -f platform/gcp-provider test=1 -o json | jq -s .)"
subject="$(sed -nE 's/^ +crossplane *= "system:serviceaccount:crossplane-system:(.*)"$/\1/p' terraform/bootstrap/gcp/main.tf)"
jq -e --arg subject "$subject" --argjson kinds "$(jq 'map(select(.kind == "Role" and .metadata.name == "reader"))[0].rules | map(.apiGroups[0] as $group | .resources[] | "\(.).\($group)") | sort' <<<"$rendered")" '
  def named($kind; $name): map(select(.kind == $kind and .metadata.name == $name))[0];
  (map(select(.kind == "Provider")) | map([.metadata.name, .spec.package, .spec.runtimeConfigRef.name]) | sort) == [
    ["crossplane-contrib-provider-family-gcp", "xpkg.crossplane.io/crossplane-contrib/provider-family-gcp:v3.2.0", "provider-family-gcp"],
    ["provider-gcp-storage", "xpkg.crossplane.io/crossplane-contrib/provider-gcp-storage:v3.2.0", "provider-gcp-storage"]] and
  all(.[] | select(.kind == "DeploymentRuntimeConfig"); .metadata.name == .spec.serviceAccountTemplate.metadata.name) and $subject == "provider-gcp-storage" and
  (named("DeploymentRuntimeConfig"; "provider-gcp-storage").spec.deploymentTemplate.spec.template.spec |
    .containers[0].args == ["--no-enable-secret-cache"] and .containers[0].volumeMounts == [{name: "places", mountPath: "/var/run/a2p/gcp", readOnly: true}] and
    .volumes == [{name: "places", projected: {sources: [{configMap: {name: "gcp-places"}}, {serviceAccountToken: {audience: "a2p-crossplane", path: "token"}}]}}]) and
  named("ConfigMap"; "gcp-places").metadata.namespace == "crossplane-system" and (named("ManagedResourceActivationPolicy"; "gcp").spec.activate | sort) == $kinds
' <<<"$provided" >/dev/null || fail "platform/gcp-provider has other versions, another ServiceAccount than terraform/bootstrap/gcp trusts, other files, or other kinds than the charts"
rendered="$of_aws"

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
if ! compgen -G 'platform/apps/placement-*.yaml' >/dev/null && [[ "$(scripts/platform.sh packages)" =~ aws|gcp ]]; then fail "a platform without a placement in a cloud would install the providers"; fi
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

# Two in Google Cloud: one with a pool of its own, and one with that of GKE.
commit placement
audience="//iam.googleapis.com/$pools/a2p-workloads/providers/cluster"
on_gcp() { A2P_ROOT="$copy" scripts/placement.sh crossplane-gcp "$@" >/dev/null; }
on_gcp google a2p-dev 123456789012 "$audience" && on_gcp gke a2p-gke 210987654321 a2p-gke.svc.id.goog || fail "scripts/placement.sh fails for Google Cloud"
[ "$(git -C "$copy" status --porcelain)" = "?? platform/access-gcp/files/pools/gke"$'\n'"?? platform/access-gcp/files/pools/google" ] || fail "scripts/placement.sh writes a placement before a commit has its pool: $(git -C "$copy" status --porcelain)"
[ "$(cat "$copy/platform/access-gcp/files/pools/google" "$copy/platform/access-gcp/files/pools/gke")" = "$pools/a2p-workloads"$'\n'"projects/210987654321/locations/global/workloadIdentityPools/a2p-gke.svc.id.goog" ] || fail "scripts/placement.sh writes other pools"
commit pools
on_gcp google a2p-dev 123456789012 "$audience" && on_gcp gke a2p-gke 210987654321 a2p-gke.svc.id.goog || fail "scripts/placement.sh fails for Google Cloud the second time"
grep -qx "  parent.a2p-placement-google: a2p-google http://gitlab.gitlab.svc/root/a2p.git $(git -C "$copy" rev-parse HEAD) object-storage-gcp access-gcp" "$copy/platform/a2p/applications.yaml" ||
  fail "the admission policy does not know the new placement in Google Cloud"
KUBECONFIG=/dev/null kubectl annotate --local -f "$copy/platform/apps" -f "$copy/platform/gcp-provider/places.yaml" test=1 -o json | jq -s -e --slurpfile golden terraform/tests/bootstrap/gcp/crossplane.json '
  def app($name): map(select(.kind == "Application" and .metadata.name == $name))[0].spec;
  (map(select(.kind == "ConfigMap" and .metadata.name == "gcp-places"))[0].data | map_values(fromjson)) as $places |
  app("gcp-provider").source.path == "platform/gcp-provider" and app("placement-google").source.path == "platform/placement-gcp" and
  app("placement-google").source.helm.valuesObject == {placement: "google", account: "a2p-dev"} and app("a2p-placement-google").source.path == "capacity/crossplane-gcp/google" and
  # The credentials are those that terraform/bootstrap/gcp gives as its output, for each project.
  ($places | keys) == ["gke.json", "google.json"] and $places["google.json"] == $golden[0] and
  ($places["gke.json"] | .audience | contains("projects/210987654321/")) and ($places["gke.json"].service_account_impersonation_url | contains("a2p-crossplane@a2p-gke.iam"))
' >/dev/null || fail "scripts/placement.sh writes something else than a placement in Google Cloud"
[ "$("$copy/scripts/platform.sh" packages | grep -c 'provider-.*gcp')" = 2 ] || fail "scripts/platform.sh does not serve the packages of Google Cloud on a platform with a placement there"
for wrong in "google a2p-dev 123456789012 $audience" "us A2P 123456789012 $audience" "us a2p-dev a2p-dev $audience" "us a2p-dev 123456789012 https:$audience" "us a2p-dev 123456789012 a2p-other.svc.id.goog" "us a2p-dev 210987654321 $audience" "us a2p-dev 123456789012"; do
  # shellcheck disable=SC2086 # one argument per word
  if on_gcp $wrong 2>/dev/null; then fail "scripts/placement.sh takes $wrong"; fi
done
[ ! -e "$copy/platform/access-gcp/files/pools/us" ] || fail "scripts/placement.sh wrote something of a placement in Google Cloud that it refused"

echo "placement_test: ok"
