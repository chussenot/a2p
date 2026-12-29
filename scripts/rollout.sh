#!/usr/bin/env bash
# What runs for the Capacities of a placement, and another version of it, step by step. The file of each says its
# version: the commit of a chart for Argo CD, the number of a root module for Terraform. No agent can change it.
#
#   scripts/rollout.sh PLACEMENT    the versions, and how many Capacities have each. Exit 1 when one has a version that
#                                 the platform does not list: the cluster refuses every change of it
#   scripts/rollout.sh PLACEMENT KIND --to VERSION [--first N]   a merge request in GitLab that gives this version to
#                                 those of the kind that have another one, or to the first N of them. The way back is
#                                 the same, with the former version
#   scripts/rollout.sh PLACEMENT KIND --settings FILE [--first N]   the same for the settings that the offerings in FILE
#                                 have today, the configuration of a2p
#
# A commit must be listed for the placement in platform/a2p/applications.yaml, on GitLab's main; a root module must be
# in terraform/modules there. Nothing changes before somebody merges.
set -euo pipefail
shopt -s inherit_errexit # a failure inside $(...) counts too
usage() { sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
fail() { echo "rollout: $*" >&2; exit 1; }

placement="${1:-}" kind="${2:-}" to="" settings="" first=""
[[ "$placement" =~ ^[a-z][a-z0-9-]*$ ]] || usage
[ $# -lt 2 ] || shift
shift
while [ $# -gt 0 ]; do
  [ $# -gt 1 ] || usage
  case "$1" in
    --to) to="$2" ;;
    --settings) settings="$(jq -ce '.offerings' "$2")" || fail "$2 has no offerings: it is not a configuration of a2p" ;;
    --first) first="$2" ;;
    *) usage ;;
  esac
  shift 2
done
if [ -n "$kind" ]; then
  [[ "$kind" =~ ^[a-z][a-z0-9-]*$ && "$first" =~ ^([1-9][0-9]*)?$ ]] || usage
  case "$to/$settings" in / | ?*/?*) usage ;; esac
  [[ "$to" =~ ^([0-9a-f]{40}|[1-9][0-9]{0,8}|)$ ]] || fail "$to is neither a commit, with its 40 digits, nor the number of a root module"
fi
cd "$(dirname "$0")/.."
main="$(scripts/gitlab.sh main)"
[ -n "$main" ] || fail "GitLab has no main: scripts/gitlab.sh push"

# A commit is the version of a chart, and a number that of a root module.
case "${#to}" in 0) modules=(argocd crossplane-aws crossplane-gcp terraform terraform-aws terraform-gcp) ;; 40) modules=(argocd crossplane-aws crossplane-gcp) ;; *) modules=(terraform terraform-aws terraform-gcp) ;; esac
# files [KIND]: those of the placement, on GitLab's main.
files() {
  local module
  for module in "${modules[@]}"; do git ls-tree -r --name-only "$main" -- "capacity/$module/$placement/${1:-}"; done | { grep '\.json$' || true; }
}
# version: of the file on the standard input: `redis COMMIT PROJECT REPOSITORY`, or `namespace NUMBER`.
version() {
  jq -r 'if .kind == "Application" then .spec | "\(.source.path | ltrimstr("platform/")) \(.source.targetRevision) \(.project) \(.source.repoURL)"
    else "\(.kind) \(.settings.root_module)" end'
}
# A placement is in one cloud, and version 2 of a root module there is no version of the same kind elsewhere.
provider="$(files | sed -nE 's,^capacity/terraform-([a-z]+)/.*,\1,p' | sort -u)"
# What the platform lists for the placement, in the same form.
listed="$(
  git show "$main:platform/a2p/applications.yaml" | KUBECONFIG=/dev/null kubectl annotate --local -f - test=1 -o json |
    jq -r --arg parent "parent.a2p-placement-$placement" 'select(.kind == "ConfigMap" and .metadata.name == "a2p-applications").data[$parent] // empty |
      split("\n")[] | split(" ") | . as [$project, $repository, $revision] | .[3:][] | "\(.) \($revision) \($project) \($repository)"'
  git ls-tree -r --name-only "$main" -- "terraform/modules/${provider:-kubernetes}" | sed -nE 's,^terraform/modules/[a-z]+/([a-z-]+)/([0-9]+)/root\.json$,\1 \2,p'
)"

if [ -z "$kind" ]; then
  used="$(for file in $(files); do git show "$main:$file" | version; done | sort | uniq -c)"
  status=0
  while read -r count what version from; do
    [ -n "$count" ] || continue
    if grep -qxF "$what $version${from:+ $from}" <<<"$listed"; then said=""; else said="   NOT LISTED: every change of these is refused" status=1; fi
    printf '%-18s %-40s %3d%s\n' "$what" "$version" "$count" "$said"
  done <<<"$used"
  # One of Argo CD's is on one line with all the charts, so it goes when no chart needs it.
  while read -r revision; do
    [ -z "$revision" ] || grep -qF " $revision " <<<"$used" || printf '%-18s %-40s none has it\n' "" "$revision"
  done <<<"$(awk 'NF == 4 {print $2}' <<<"$listed" | sort -u)"
  exit $status
fi

# another MODULE: the file on the standard input with the version, or with the settings of its offering.
another() {
  jq --arg to "$to" --argjson offerings "${settings:-null}" --arg placement "$placement" --arg kind "$kind" --arg module "$1" '
    (.kind == "Application") as $argocd |
    if $offerings == null then
      if $argocd then .spec.source.targetRevision = $to else .settings.root_module = ($to | tonumber) end
    else
      (if $argocd then .spec.source.helm.valuesObject.plan else .parameters.plan end // "") as $plan |
      ($offerings | map(select(.kind == $kind and (.plan // "") == $plan and .module == $module and
        (.placements | index($placement))))[0].settings) as $new |
      if $new == null then .
      elif $argocd then
        .spec.source.helm.valuesObject |= (
          if $new.storage_mib != .storageMiB then error("the storage of \(.name) is \(.storageMiB) MiB, and a volume keeps its size: \($new.storage_mib) is for new ones only") else . end |
          reduce ({memory_mib: "memoryMiB", max_connections: "maxConnections", expire_noncurrent_days: "expireNoncurrentDays", soft_delete_days: "softDeleteDays"} | to_entries[] | select($new[.key])) as $one
            (.; .[$one.value] = $new[$one.key]))
      else .settings = $new end
    end'
}
changed="" count=0 names=""
for file in $(files "$kind"); do
  [ "$count" != "$first" ] || break
  before="$(git show "$main:$file")"
  after="$(another "$(cut -d/ -f2 <<<"$file")" <<<"$before")" || fail "nothing was written"
  [ "$(jq -Sc . <<<"$before")" != "$(jq -Sc . <<<"$after")" ] || continue
  now="$(version <<<"$after")"
  grep -qxF "$now" <<<"$listed" || fail "nothing was written: the platform does not list $now for $placement. It has:"$'\n'"$(grep -E "^$kind(-aws|-gcp)? " <<<"$listed" || echo none)"
  changed+="100644 blob $(git hash-object -w --stdin <<<"$after")"$'\t'"$file"$'\n'
  name="$(basename "$file" .json)"
  if [ -n "$to" ]; then names+="- $name, which has $(version <<<"$before" | cut -d' ' -f2)"$'\n'; else names+="- $name"$'\n'; fi
  count=$((count + 1))
done
[ "$count" -gt 0 ] || fail "no $kind of $placement has another one${settings:+, or its plan is not offered there}"

index="$(mktemp -d)"
export GIT_INDEX_FILE="$index/index"
trap 'rm -rf "$index"' EXIT
git read-tree "$main"
printf %s "$changed" | git update-index --index-info
tree="$(git write-tree)"
unset GIT_INDEX_FILE
title="feat($kind): give $count of $placement ${to:-the settings of today}"
text="It keeps what an agent asked for, and changes what runs for it:"$'\n\n'"$names"
commit="$(git commit-tree "$tree" -p "$main" -m "$title" -m "$text")"
branch="rollout/$placement-$kind-${commit:0:12}"
git -c push.negotiate=false push --quiet gitlab "$commit:refs/heads/$branch"
project="$(scripts/gitlab.sh api projects/root%2Fa2p | jq .id)"
request() {
  scripts/gitlab.sh api "projects/$project/merge_requests" --data-urlencode "source_branch=$branch" --data target_branch=main --data remove_source_branch=true \
    --data-urlencode "title=$title" --data-urlencode "description=$text"
}
# For a moment after a push, GitLab can say that the branch does not exist.
made=""
for _ in {1..9}; do ! made="$(request 2>/dev/null)" || break; sleep 1; done
[ -n "$made" ] || made="$(request)"
jq <<<"$made" -r '"merge request !\(.iid): \(.title)\n\(.web_url)"'
printf %s "$names"
