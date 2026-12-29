#!/usr/bin/env bash
# Self-test of scripts/rollout.sh, with a repository in place of GitLab's: which files a rollout changes, what it changes
# in them, and what it refuses. That a Capacity keeps running is tried on the cluster (scripts/e2e.py).
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "rollout_test: $*" >&2; [ ! -s "$tmp/out" ] || sed 's/^/  /' "$tmp/out" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com T="$tmp"
git init --quiet --bare "$tmp/gitlab"
git init --quiet --initial-branch=main "$tmp/work"
work() { git -C "$tmp/work" "$@"; }
work remote add gitlab "$tmp/gitlab"
mkdir -p "$tmp/work/scripts" "$tmp/bin"
cp scripts/rollout.sh "$tmp/work/scripts/"
cp mise.toml mise.lock "$tmp/work/" # for mise's shims
cat >"$tmp/work/scripts/gitlab.sh" <<'SH'
#!/bin/bash
case "$1 ${2:-}" in
  "main ") git fetch --quiet gitlab main && git rev-parse FETCH_HEAD ;;
  "api projects/root%2Fa2p") echo '{"id": 7}' ;;
  "api projects/7/merge_requests")
    if [ ! -e "$T/pushed" ]; then : >"$T/pushed"; exit 22; fi # GitLab does not know the branch yet
    rm "$T/pushed"
    printf '%s\n' "$@" >"$T/request"; echo '{"iid": 3, "title": "made", "web_url": "http://gitlab.example/3"}' ;;
  *) echo "gitlab.sh does not know: $*" >&2; exit 9 ;;
esac
SH
chmod +x "$tmp/work/scripts/gitlab.sh"
export MISE_TRUSTED_CONFIG_PATHS="$tmp/work"

former="$(printf 'a%.0s' {1..40})" new="$(printf 'b%.0s' {1..40})"
repository=http://gitlab.gitlab.svc/root/a2p.git
# service KIND NAME REVISION: a file as a2p writes it, in the placement there.
service() {
  mkdir -p "$tmp/work/capacity/argocd/there/$1"
  jq -n --arg kind "$1" --arg name "$2" --arg revision "$3" --arg repository $repository '{apiVersion: "argoproj.io/v1alpha1", kind: "Application",
    metadata: {name: "a2p-\($kind)-\($name)", namespace: "argocd"}, spec: {project: "a2p-there", source: {repoURL: $repository, targetRevision: $revision, path: "platform/\($kind)",
      helm: {valuesObject: ({name: $name, owner: "agt-1"} + if $kind == "redis" then {plan: "tiny", memoryMiB: 64, storageMiB: 256} else {} end)}}}}' >"$tmp/work/capacity/argocd/there/$1/$2.json"
}
# lists REVISION...: what the platform allows, each with the charts redis and attachment.
lists() {
  local revision
  mkdir -p "$tmp/work/platform/a2p"
  { printf 'apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a2p-applications, namespace: argocd}\ndata:\n  parent.a2p-redis: default %s main redis\n  parent.a2p-placement-there: |-\n' $repository
    for revision in "$@"; do echo "    a2p-there $repository $revision redis attachment"; done; } >"$tmp/work/platform/a2p/applications.yaml"
}
merge() { work add -A; work commit --quiet -m "${1:-state}"; work push --quiet gitlab HEAD:main; }
rollout() { (cd / && "$tmp/work/scripts/rollout.sh" "$@") >"$tmp/out" 2>&1; }
# refused WHAT WHY ARGUMENTS...: it fails, says why, and sends nothing.
refused() {
  local before what="$1" why="$2"
  before="$(git -C "$tmp/gitlab" for-each-ref)"
  shift 2
  if rollout "$@"; then fail "$what was accepted"; fi
  grep -qF -- "$why" "$tmp/out" || fail "$what: it does not say '$why'"
  [ "$(git -C "$tmp/gitlab" for-each-ref)" = "$before" ] || fail "$what: something was sent"
}
# accepted: the branch of the last request is merged. changes: what it changed, each file with its new lines.
accepted() { work fetch --quiet gitlab "$(sed -n 's/^source_branch=//p' "$tmp/request")"; work merge --quiet --ff-only FETCH_HEAD; work push --quiet gitlab HEAD:main; }
changes() { work diff --unified=0 HEAD~1 HEAD | sed -nE 's,^\+\+\+ b/,,p; s/^\+ +//p' | paste -sd ' '; }

lists "$former"
service redis one "$former"
service redis two "$former"
service redis zeta "$former"
service attachment att "$former"
mkdir -p "$tmp/work/capacity/argocd/there-not/redis" "$tmp/work/capacity/terraform/there/namespace" "$tmp/work/terraform/modules/kubernetes/namespace/1"
cp "$tmp/work/capacity/argocd/there/redis/one.json" "$tmp/work/capacity/argocd/there-not/redis/one.json"
echo "for people" >"$tmp/work/capacity/argocd/there/README.md"
echo '{}' >"$tmp/work/terraform/modules/kubernetes/namespace/1/root.json"
echo '{"format": 2, "kind": "namespace", "name": "team", "parameters": {"pods": 5}, "settings": {"root_module": 1}}' >"$tmp/work/capacity/terraform/there/namespace/team.json"
merge

rollout there || fail "the versions"
[ "$(tr -s ' ' <"$tmp/out")" = "attachment $former 1"$'\n'"namespace 1 1"$'\n'"redis $former 3" ] || fail "the versions are not those of the files"
refused "a commit that is not listed" "the platform does not list redis $new" there redis --to "$new"
refused "a branch" "neither a commit" there redis --to main
refused "a root module that is not there" "does not list namespace 2" there namespace --to 2
refused "the version that all have" "no redis of there has another one" there redis --to "$former"
refused "a file that is no configuration" "has no offerings" there redis --settings /dev/null
echo '{"offerings": []}' >"$tmp/config.json"
refused "two things at once" "scripts/rollout.sh PLACEMENT" there redis --to "$former" --settings "$tmp/config.json"
refused "a number of 0" "scripts/rollout.sh PLACEMENT" there redis --to "$new" --first 0
refused "a kind without a version" "scripts/rollout.sh PLACEMENT" there redis

# The first one, then the others, then back.
lists "$former" "$new"
merge
rollout there && grep -q "$new *none has it" "$tmp/out" || fail "it does not say that nobody has a version"
rollout there redis --to "$new" --first 1 || fail "a rollout to one"
grep -qx "description=.*" "$tmp/request" && grep -qx -- "- one, which has $former" "$tmp/request" || fail "the merge request does not say who is changed, and what they had"
[ "$(git -C "$tmp/gitlab" rev-parse main)" = "$(work rev-parse HEAD)" ] || fail "main changed before anybody merged"
accepted
[ "$(changes)" = "capacity/argocd/there/redis/one.json \"targetRevision\": \"$new\"," ] || fail "a rollout to one changed: $(changes)"
rollout there redis --to "$new" || fail "a rollout to the others"
accepted
[ "$(changes)" = "capacity/argocd/there/redis/two.json \"targetRevision\": \"$new\", capacity/argocd/there/redis/zeta.json \"targetRevision\": \"$new\"," ] || fail "a rollout to the others changed: $(changes)"
rollout there redis --to "$former" --first 2 || fail "the way back"
accepted
rollout there && [ "$(tr -s ' ' <"$tmp/out" | grep redis)" = "redis $former 2"$'\n'"redis $new 1" ] || fail "the way back for two of three"

# A version that somebody has and that is not listed any more.
lists "$new"
merge
if rollout there; then fail "a version that is in use and not listed ends with 0"; fi
grep -q "^redis *$former *2 *NOT LISTED" "$tmp/out" && grep -q "^redis *$new *1$" "$tmp/out" || fail "it does not say which version is not listed"

# The settings that the offering has today, for those of its plan.
offers() { jq -n --argjson memory "$1" --argjson storage "$2" --arg placement "${3:-there}" '{offerings: [{kind: "redis", plan: "tiny", module: "argocd", placements: [$placement],
  settings: {memory_mib: $memory, storage_mib: $storage}}, {kind: "redis", plan: "tiny", module: "helm", placements: ["there"], settings: {memory_mib: 1, storage_mib: 1}}]}' >"$tmp/config.json"; }
lists "$former" "$new"
merge
offers 96 256
rollout there redis --settings "$tmp/config.json" --first 1 || fail "other settings"
accepted
[ "$(changes)" = 'capacity/argocd/there/redis/one.json "memoryMiB": 96,' ] || fail "other settings changed: $(changes)"
offers 96 512
refused "another size of a volume" "a volume keeps its size" there redis --settings "$tmp/config.json"
offers 128 256 elsewhere
refused "an offering of another placement" "its plan is not offered there" there redis --settings "$tmp/config.json"

# What Crossplane makes in AWS: a kind with a chart of another name, whose offering names another module.
mkdir -p "$tmp/work/capacity/crossplane-aws/cloud/object-storage" "$tmp/work/capacity/terraform-aws/cloud/object-storage"
jq --arg revision "$former" --arg repository $repository -n '{kind: "Application", metadata: {name: "a2p-os-stems"}, spec: {project: "a2p-cloud", source: {repoURL: $repository, targetRevision: $revision,
  path: "platform/object-storage-aws", helm: {valuesObject: {name: "stems", plan: "standard", expireNoncurrentDays: 30}}}}}' >"$tmp/work/capacity/crossplane-aws/cloud/object-storage/stems.json"
echo '{"format": 2, "kind": "object-storage", "name": "masters", "parameters": {"plan": "standard"}, "settings": {"expire_noncurrent_days": 30, "root_module": 1}}' >"$tmp/work/capacity/terraform-aws/cloud/object-storage/masters.json"
mkdir -p "$tmp/work/terraform/modules/"{aws/object-storage/1,gcp/object-storage/2}
echo '{}' | tee "$tmp/work/terraform/modules/aws/object-storage/1/root.json" >"$tmp/work/terraform/modules/gcp/object-storage/2/root.json"
for revision in "$former" "$new"; do echo "    a2p-cloud $repository $revision object-storage-aws access-aws"; done | sed '1i\  parent.a2p-placement-cloud: |-' >>"$tmp/work/platform/a2p/applications.yaml"
merge
rollout cloud || fail "the versions in AWS"
[ "$(tr -s ' ' <"$tmp/out" | head -2)" = "object-storage 1 1"$'\n'"object-storage-aws $former 1" ] || fail "the versions in AWS are not those of the files"
refused "a root module of another cloud" "does not list object-storage 2" cloud object-storage --to 2
rollout cloud object-storage --to "$new" || fail "another chart for a storage"
accepted
[ "$(changes)" = "capacity/crossplane-aws/cloud/object-storage/stems.json \"targetRevision\": \"$new\"," ] || fail "another chart for a storage changed: $(changes)"
echo '{"offerings": [{"kind": "object-storage", "plan": "standard", "module": "crossplane-aws", "placements": ["cloud"], "settings": {"expire_noncurrent_days": 7}}]}' >"$tmp/config.json"
rollout cloud object-storage --settings "$tmp/config.json" || fail "other settings of a storage"
accepted
[ "$(changes)" = 'capacity/crossplane-aws/cloud/object-storage/stems.json "expireNoncurrentDays": 7' ] || fail "other settings of a storage changed: $(changes)"
# In Google Cloud, where a storage has a second setting.
mkdir -p "$tmp/work/capacity/crossplane-gcp/google/object-storage"
jq '.spec |= (.project = "a2p-google" | .source |= (.path = "platform/object-storage-gcp" | .helm.valuesObject.softDeleteDays = 7))' \
  "$tmp/work/capacity/crossplane-aws/cloud/object-storage/stems.json" >"$tmp/work/capacity/crossplane-gcp/google/object-storage/stems.json"
for revision in "$former" "$new"; do echo "    a2p-google $repository $revision object-storage-gcp access-gcp"; done | sed '1i\  parent.a2p-placement-google: |-' >>"$tmp/work/platform/a2p/applications.yaml"
merge
rollout google object-storage --to "$former" || fail "the former chart for a storage in Google Cloud"
accepted
[ "$(changes)" = "capacity/crossplane-gcp/google/object-storage/stems.json \"targetRevision\": \"$former\"," ] || fail "another chart for a storage in Google Cloud changed: $(changes)"
refused "a chart that is not listed" "object-storage-gcp $new" google object-storage --to 9999999999999999999999999999999999999999
echo '{"offerings": [{"kind": "object-storage", "plan": "standard", "module": "crossplane-gcp", "placements": ["google"], "settings": {"expire_noncurrent_days": 7, "soft_delete_days": 30}}]}' >"$tmp/config.json"
rollout google object-storage --settings "$tmp/config.json" || fail "other settings of a storage in Google Cloud"
accepted
[ "$(changes)" = 'capacity/crossplane-gcp/google/object-storage/stems.json "softDeleteDays": 30' ] || fail "other settings of a storage in Google Cloud changed: $(changes)"

# A root module.
mkdir "$tmp/work/terraform/modules/kubernetes/namespace/2"
echo '{}' >"$tmp/work/terraform/modules/kubernetes/namespace/2/root.json"
merge
rollout there namespace --to 2 || fail "another root module"
accepted
work show HEAD:capacity/terraform/there/namespace/team.json | jq -e '.settings == {root_module: 2} and .parameters == {pods: 5}' >/dev/null || fail "the root module is not the new one"
echo "rollout_test: ok"
