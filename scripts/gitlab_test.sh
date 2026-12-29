#!/usr/bin/env bash
# Self-test of scripts/gitlab.sh push, backup, argocd and secret, with local repositories in the place
# of GitHub and GitLab, and stand-ins for the cluster and GitLab's API.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "gitlab_test: $*" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

mkdir "$tmp/bin"
printf '#!/bin/sh\ncase "$1" in network) echo "fc00::/64 192.0.2.0/24 " ;; *) echo 192.0.2.1 ;; esac\n' >"$tmp/bin/docker"
# GitLab's API: records each call, keeps the deploy tokens, the runners and the schedules as files, accepts the rest.
cat >"$tmp/bin/curl" <<'SH'
#!/bin/bash
cat >/dev/null
echo "curl $*" >>"$T/calls"
case "$*" in
  *api/v4/user/runners*)
    id=$(($(cat "$T/last-runner") + 1)); echo "$id" >"$T/last-runner"
    jq -cn --argjson id "$id" --arg d "$(grep -oE 'description=[a-z-]+' <<<"$*" | cut -d= -f2)" '{id: $id, description: $d}' >"$T/runners/$id"
    echo "{\"id\": $id, \"token\": \"glrt-secret-$id\"}" ;;
  # It gets the token as a file, whose name is all that a command line shows.
  *runners/verify*) id="$(sed 's/.*glrt-secret-//' "$(grep -oE '@[^ ]+' <<<"$*" | cut -c2-)")"; [ -e "$T/runners/${id:-none}" ] || exit 22; echo "{\"id\": $id}" ;;
  *DELETE*runners/*) rm "$T/runners/$(grep -oE 'runners/[0-9]+' <<<"$*" | cut -d/ -f2)" ;;
  *projects/*/runners*) cat "$T"/runners/* 2>/dev/null | jq -cs . ;;
  *--data*protected_tags) echo '[{"name": "*", "create_access_levels": [{"access_level": 0}]}]' >"$T/tags" ;;
  *DELETE*protected_tags/*) ;;
  *protected_tags*) cat "$T/tags" ;;
  *--data*pipeline_schedules*) echo '[{"id": 5, "description": "refresh and finish"}]' >"$T/schedules" ;;
  *pipeline_schedules*) cat "$T/schedules" ;;
  *projects/root%2Fa2p/ci/lint*) cat "$T/lint" ;;
  *--data*protected_branches) echo '{"push_access_levels": [{"access_level": 40}], "merge_access_levels": [{"access_level": 0}]}' >"$T/branch" ;;
  *DELETE*protected_branches/*) ;;
  *protected_branches/pipelines) [ -e "$T/branch" ] || exit 22; cat "$T/branch" ;;
  *projects/root%2Fa2p) echo '{"id": 7, "path_with_namespace": "root/a2p"}' ;;
  *deploy_tokens/*DELETE* | *DELETE*deploy_tokens/*) rm "$T/tokens/$(grep -oE 'deploy_tokens/[0-9]+' <<<"$*" | cut -d/ -f2)" ;;
  *name=argocd*)
    id=$(($(cat "$T/last") + 1)); echo "$id" >"$T/last"
    expires="$(grep -oE 'expires_at=[0-9-]+' <<<"$*" | cut -d= -f2)"
    jq -cn --argjson id "$id" --arg e "${expires}T00:00:00.000Z" '{id: $id, name: "argocd", username: "gitlab+deploy-token-\($id)", expires_at: $e}' >"$T/tokens/$id"
    jq -c --arg t "gldt-secret-$id" '. + {token: $t}' "$T/tokens/$id" ;;
  *api/v4/user*) cat "$T/user" ;;
  *deploy_tokens*) [ ! -e "$T/list-down" ] || exit 22; cat "$T"/tokens/* | jq -cs . ;;
esac
SH
# The cluster: what lives in it, the Secret, and a repository server that reads or does not.
cat >"$tmp/bin/kubectl" <<'SH'
#!/bin/bash
echo "kubectl $*" >>"$T/calls"
[ ! -e "$T/cluster-down" ] || exit 1
# made NAMESPACE NAME [TIME]: something that Crossplane has, and made in GitLab at TIME.
made() {
  jq -n --arg namespace "$1" --arg name "$2" --arg time "${3:-}" '{items: [{metadata: ({$namespace, $name} +
    if $time == "" then {} else {annotations: {"crossplane.io/external-create-succeeded": $time}} end)}]}'
}
case "$*" in
  *"get namespaces"*) cat "$T/live/namespaces" ;;
  *"get crd"*) [ ! -e "$T/crd-down" ] || exit 1; printf 'customresourcedefinition.apiextensions.k8s.io/%s\n' applications.argoproj.io groups.groups.gitlab.m.crossplane.io ;;
  *"get applications"*) cat "$T/live/applications" ;;
  *"get groups.groups.gitlab.m.crossplane.io --all"*) (made a parent 2026-01-01T10:00:05Z; made b child) | jq -s '{items: map(.items[])}' ;;
  *" get groups.groups.gitlab.m.crossplane.io child --ignore-not-found"*) [ ! -e "$T/stays" ] || echo child ;;
  *patch*child*) [ ! -e "$T/child-fails" ] ;;
  *"get groups"*) cat "$T/live/groups" ;;
  *"get secret a2p-repository"* | *"get secret gitlab-token"*) cat "$T/secret" ;;
  *"get secret runners"*) cat "$T/runners-secret" ;;
  *exec*) read -r user && read -r token && echo "$user $token" >"$T/tried" && [ ! -e "$T/unreadable" ] ;;
  *"apply --server-side"*)
    cat >"$T/applied"
    if grep -q '"name": "runners"' "$T/applied"; then mv "$T/applied" "$T/runners-secret"; else mv "$T/applied" "$T/secret"; fi ;;
esac
SH
chmod +x "$tmp/bin/"*
export T="$tmp" PATH="$tmp/bin:$PATH" HOME="$tmp" XDG_CONFIG_HOME="$tmp/config" GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1
unset KIND_CLUSTER GITLAB_MAIN
mkdir -p "$tmp/config/a2p" "$tmp/tokens" "$tmp/live" "$tmp/runners"
echo '[]' | tee "$tmp/tags" >"$tmp/schedules"
echo 0 >"$tmp/last-runner"
echo '{"valid": true, "errors": []}' >"$tmp/lint"
touch "$tmp/calls" "$tmp/runners-secret" "$tmp/secret" "$tmp/live/applications" "$tmp/live/groups"
echo 0 >"$tmp/last"
echo glpat-test >"$tmp/config/a2p/gitlab-token"
git config --global user.name test
git config --global user.email test@example.com
git config --global init.defaultBranch main
git config --global protocol.file.allow always
git config --global "url.$tmp/gitlab.git.insteadOf" http://192.0.2.1:30080/root/a2p.git

git init -q --bare "$tmp/github.git"
git init -q --bare "$tmp/gitlab.git"
git init -q "$tmp/work"
mkdir -p "$tmp/work/scripts" "$tmp/work/platform/a2p-server" "$tmp/work/terraform" "$tmp/work/templates" "$tmp/work/cmd/a2p-terraform"
cp platform/a2p-server/config.json "$tmp/work/platform/a2p-server/"
echo '          image: a2p/a2p:unbuilt' >"$tmp/work/platform/a2p-server/server.yaml"
cp scripts/gitlab.sh "$tmp/work/scripts/"
cp platform/root.yaml "$tmp/work/platform/"
touch "$tmp/work/terraform/main.tf" "$tmp/work/templates/job.yml" "$tmp/work/cmd/a2p-terraform/main.go"
echo 'image: a2p/a2p-terraform:unbuilt' >"$tmp/work/.gitlab-ci.yml"
# What it is given to load, and where GitLab's main was at that time.
cat >"$tmp/work/scripts/platform.sh" <<'SH'
#!/bin/bash
echo "$1 $(ls "$2/platform" | tr '\n' ' ')main=$(git --git-dir="$T/gitlab.git" rev-parse -q --verify main)" >>"$T/loads"
cat "$2/.gitlab-ci.yml" "$2/platform/a2p-server/server.yaml" >"$T/loaded"
# Somebody merges in GitLab while the images are loaded.
if [ -e "$T/race" ]; then
  main="$(git --git-dir="$T/gitlab.git" rev-parse main)"
  git --git-dir="$T/gitlab.git" update-ref refs/heads/main "$(git --git-dir="$T/gitlab.git" commit-tree -p "$main" -m race "$main^{tree}")"
fi
SH
chmod +x "$tmp/work/scripts/platform.sh"
touch "$tmp/loads"
cd "$tmp/work"
git add .
git commit -qm start
git remote add origin "$tmp/github.git"
git push -q origin main
run() { scripts/gitlab.sh "$@" >"$tmp/out" 2>&1; }
ours() { git -C "$tmp/gitlab.git" rev-parse -q --verify main; }
# merged_in REPOSITORY FILE [CONTENT]: a commit made on the main of another repository.
merged_in() {
  git clone -q "$tmp/$1.git" "$tmp/other"
  mkdir -p "$(dirname "$tmp/other/$2")"
  echo "${3:-}" >"$tmp/other/$2"
  git -C "$tmp/other" add "$2"
  git -C "$tmp/other" commit -qm "$2" --author "alice <alice@a2p.invalid>"
  git -C "$tmp/other" push -q origin main
  rm -rf "$tmp/other"
  git fetch -q origin
}

# An empty GitLab is not filled with a commit that lacks what lives in the cluster.
# namespaces [NAME]...: what the cluster has, those called "own-" with a state of their own.
namespaces() {
  jq -n '{items: [{metadata: {name: "default"}}, ($ARGS.positional[] | {metadata: {name: "a2p-ns-\(.)", annotations: (
    {"a2p.chussenot.github.io/owner": "agt-1"} + if startswith("own-") then {"a2p.chussenot.github.io/uid": "cap-1"} else {} end)}})]}' --args "$@" >"$tmp/live/namespaces"
}
namespaces team own-team
# applications [PARENT CHART NAME]...: what Argo CD has, with the platform's own, which are no request.
applications() {
  jq -n '
    def application($parent; $name; $source): {metadata: {name: $name, annotations: {
      "argocd.argoproj.io/tracking-id": "\($parent):argoproj.io/Application:argocd/\($name)"}}, spec: {source: $source}};
    ($ARGS.positional | [recurse(if length > 0 then .[3:] else empty end) | select(length > 0)[:3]]) as $requests |
    {items: ([{metadata: {name: "platform"}, spec: {source: {path: "platform/apps"}}}, application("platform"; "gitlab"; {path: "platform/gitlab"})] +
      ($requests | map(application("platform"; .[0]; {path: "platform/\(.[0])"}))) +
      ($requests | map(application(.[0]; "a2p-\(.[1])-\(.[2])"; {path: "platform/\(.[1])", helm: {valuesObject: {name: .[2]}}}))))}' \
    --args "$@" >"$tmp/live/applications"
}
# A name can look like that of another kind's Application.
applications a2p-caches cache hot a2p-redis redis orders a2p-redis redis a2p-att-x a2p-postgresql postgresql ledger a2p-mysql mysql shop \
  a2p-rabbitmq rabbitmq jobs a2p-kafka kafka events a2p-kafka kafka a2p-redis-l a2p-attachments attachment orders-team \
  a2p-placement-local redis tiny a2p-placement-local-b postgresql a2p-redis-m a2p-placement-local-b attachment tiny-team \
  a2p-placement-aws-eu object-storage-aws stems a2p-placement-aws-eu access-aws encoder a2p-placement-gcp-eu object-storage-gcp stems
echo group.groups.gitlab.m.crossplane.io/a2p-group-crew >"$tmp/live/groups"
if run push; then fail "an empty GitLab was filled without the files of what lives"; fi
[ "$(grep '\.json$' "$tmp/out" | sort)" = "$(printf '%s.json\n' terraform/platform/capacity/team capacity/terraform/local/namespace/own-team platform/a2p-{caches/hot,redis/orders,redis/a2p-att-x} \
  platform/a2p-{postgresql/ledger,mysql/shop,rabbitmq/jobs,kafka/events,kafka/a2p-redis-l,attachments/orders-team,groups/crew} \
  capacity/argocd/{local/redis/tiny,local-b/postgresql/a2p-redis-m,local-b/attachment/tiny-team} capacity/crossplane-aws/aws-eu/{object-storage/stems,access/encoder} capacity/crossplane-gcp/gcp-eu/object-storage/stems | sort)" ] ||
  fail "the refusal names other files than those of what lives: $(cat "$tmp/out")"
# The cache alone from here on: it is the one that GitLab's main gets below.
applications a2p-caches cache hot
if ours; then fail "a refused push filled GitLab"; fi
touch "$tmp/cluster-down"
if run push; then fail "an empty GitLab was filled although the cluster could not be read"; fi
rm "$tmp/cluster-down"
touch "$tmp/crd-down"
namespaces
if run push; then fail "an empty GitLab was filled although what Argo CD has could not be read"; fi
rm "$tmp/crd-down"
namespaces team
run push --accept-removal || fail "push --accept-removal: $(cat "$tmp/out")"
[ "$(ours)" = "$(git rev-parse origin/main)" ] || fail "GitLab was not filled"
grep -q 'squash_option=never' "$tmp/calls" || fail "push does not forbid squashing"
[ "$(cat "$tmp/loads")" = "load a2p-server root.yaml main=" ] || fail "the images were not loaded before main moved: $(cat "$tmp/loads")"

# The pipeline is on a branch that only a Maintainer writes, with the image that was loaded, and nobody overrides its variables.
pipelines() { git --git-dir="$tmp/gitlab.git" "$@"; }
sent() { pipelines show pipelines:.gitlab-ci.yml pipelines:platform/a2p-server/server.yaml; }
sent="$(sent)"
[[ "$sent" =~ ^image:\ a2p/a2p-terraform:[0-9a-f]{16}$'\n'\ +image:\ a2p/a2p:[0-9a-f]{16}$ ]] && [ "$sent" = "$(cat "$tmp/loaded")" ] || fail "the pipeline and a2p do not name the images that were loaded: $sent, $(cat "$tmp/loaded")"
[ "$(pipelines ls-tree -r --name-only pipelines | paste -sd ' ')" = ".gitlab-ci.yml platform/a2p-server/config.json platform/a2p-server/server.yaml templates/job.yml" ] ||
  fail "the branch pipelines has other files than those of the pipeline and of a2p"
# What the installation adds to a2p's configuration, and nothing else.
jq -e --slurpfile file platform/a2p-server/config.json '. == ($file[0] * {public_url: "https://192.0.2.1:30443", agent_profile_networks: ["192.0.2.0/24"],
  gitlab: {project_id: 7, username: "a2p-server-7"}})' <<<"$(pipelines show pipelines:platform/a2p-server/config.json)" >/dev/null || fail "a2p's configuration is not the one of this installation"
for setting in ci_config_path=.gitlab-ci.yml@root/a2p:pipelines merge_method=merge \
  only_allow_merge_if_pipeline_succeeds=true allow_merge_on_skipped_pipeline=false "urlencode merge_commit_template=Merge branch '%\{source_branch\}' into" 'name=pipelines --data push_access_level=40 --data merge_access_level=0' ci_pipeline_variables_minimum_override_role=no_one_allowed auto_cancel_pending_pipelines=disabled \
  shared_runners_enabled=false group_runners_enabled=false forking_access_level=disabled 'ci_id_token_sub_claim_components\[\]=job_project_id --data .*=ref_type --data .*=ref --data .*=ref_protected' 'name=\* --data create_access_level=0'; do
  grep -qE -- "--data[ -]$setting" "$tmp/calls" || fail "push does not set $setting"
done
[ "$(jq -r '.data | map_values(@base64d) | "\(.plan) \(.apply)"' "$tmp/runners-secret")" = "glrt-secret-1 glrt-secret-2" ] || fail "the Secret does not have the tokens of the runners"
[ "$(grep -c 'runner_type=project_type --data project_id=7 .*run_untagged=false --data locked=true .*/user/runners$' "$tmp/calls")" = 2 ] || fail "the runners are not of root/a2p alone"
grep -q 'tag_list=terraform-apply .*access_level=ref_protected .*/user/runners$' "$tmp/calls" || fail "the runner that applies takes jobs of any branch"

# Only GitHub moved: a fast-forward. Nothing to load, as the platform did not change.
merged_in github work
# Not while GitLab cannot read the pipeline: it would run nothing for what is merged.
former="$(ours)"
echo '{"valid": false, "errors": ["line 46"]}' >"$tmp/lint"
if run push || ! grep -q "GitLab cannot read the pipeline: line 46" "$tmp/out" || [ "$(ours)" != "$former" ]; then fail "main moved with a pipeline that GitLab cannot read: $(cat "$tmp/out")"; fi
echo '{"valid": true, "errors": []}' >"$tmp/lint"
run push || fail "fast-forward: $(cat "$tmp/out")"
[ "$(ours)" = "$(git rev-parse origin/main)" ] || fail "GitLab's main is not GitHub's"
[ "$(wc -l <"$tmp/loads")" = 1 ] || fail "images were loaded for a commit that changes none"
[ "$(pipelines rev-list --count pipelines)" = 1 ] || fail "a pipeline that did not change was sent again"
[ "$(cat "$tmp/last-runner")" = 2 ] || fail "runners that work were made again"
grep -q 'request PUT .*active=true .*pipeline_schedules/5$' "$tmp/calls" || fail "the schedule was not found again"

# A change of what the image has: another name of the image, loaded first.
merged_in github cmd/a2p-terraform/main.go new
run push || fail "a new program: $(cat "$tmp/out")"
[ "$(wc -l <"$tmp/loads")/$(pipelines rev-list --count pipelines)" = 2/2 ] && [ "$(sent | head -1)" != "$(head -1 <<<"$sent")" ] &&
  [ "$(sent | tail -1)" = "$(tail -1 <<<"$sent")" ] && [ "$(sent)" = "$(cat "$tmp/loaded")" ] || fail "a new program did not give its image another name, or it was not loaded, or the other image has another name too"
merged_in github cmd/a2p/main.go new
former="$(sent)"
run push || fail "a new server: $(cat "$tmp/out")"
[ "$(pipelines rev-list --count pipelines)" = 3 ] && [ "$(sent | tail -1)" != "$(tail -1 <<<"$former")" ] && [ "$(sent | head -1)" = "$(head -1 <<<"$former")" ] &&
  [ "$(sent)" = "$(cat "$tmp/loaded")" ] || fail "a new server did not give its image another name, or it was not loaded"

# Another project has the name, or another GitLab: the token of the one is nothing there. Those with no token go.
rm "$tmp/runners/2"
echo '{"id": 3, "description": "terraform-apply"}' >"$tmp/runners/3"
echo '{"id": 4, "description": "of a person"}' >"$tmp/runners/4"
echo 4 >"$tmp/last-runner"
run project || fail "project: $(cat "$tmp/out")"
[ "$(ls "$tmp/runners" | paste -sd ' ')" = "1 4 5" ] || fail "the runners are not one for each token, and those of others: $(ls "$tmp/runners")"
[ "$(jq -r '.data | map_values(@base64d) | "\(.plan) \(.apply)"' "$tmp/runners-secret")" = "glrt-secret-1 glrt-secret-5" ] || fail "the token of a new runner is not in the Secret"

# Only GitLab moved: nothing to do, and the request stays.
merged_in gitlab platform/a2p-caches/hot.json
before="$(ours)"
run push || fail "nothing new: $(cat "$tmp/out")"
[ "$(ours)" = "$before" ] || fail "a push without anything new moved GitLab's main"

# A main that was restored: what lives and is not on it is named, and only that.
namespaces
applications a2p-caches cache hot a2p-placement-aws-eu object-storage-aws stems
true >"$tmp/live/groups"
[ "$(scripts/gitlab.sh missing 2>/dev/null)" = capacity/crossplane-aws/aws-eu/object-storage/stems.json ] || fail "missing does not name what the restored main lacks: $(scripts/gitlab.sh missing 2>&1)"
touch "$tmp/cluster-down"
if run missing; then fail "missing ends with 0 although the cluster could not be read"; fi
rm "$tmp/cluster-down"
applications a2p-caches cache hot

# Both moved: a merge commit in GitLab, whose first parent is GitLab's main; GitHub is not touched.
merged_in github platform/new.yaml
github="$(git rev-parse origin/main)"
status="$(git status --porcelain; git rev-parse HEAD)"
run push || fail "merge: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" rev-parse main^1 main^2)" = "$before"$'\n'"$github" ] || fail "GitLab's main is not a merge of the two"
[ "$(git -C "$tmp/github.git" rev-parse main)" = "$github" ] || fail "GitHub's main moved"
[ "$(git status --porcelain; git rev-parse HEAD)" = "$status" ] || fail "push touched the work tree"
grep -q "new.yaml.* main=$before\$" "$tmp/loads" || fail "the images of the merge were not loaded before main moved: $(cat "$tmp/loads")"

# A program that was merged in GitLab: the next push names its image, and loads it.
merged_in gitlab cmd/a2p-terraform/main.go newer
run push || fail "a program that was merged in GitLab: $(cat "$tmp/out")"
[ "$(sent)" = "$(cat "$tmp/loaded")" ] && [ "$(pipelines rev-list --count pipelines)" = 4 ] || fail "the pipeline names an image that was not loaded"

# A merge in GitLab during a push: it stays, and the push says that it did not happen.
merged_in github platform/newer.yaml
touch "$tmp/race"
if run push; then fail "a push that did not move main ended with 0"; fi
rm "$tmp/race"
[ "$(git -C "$tmp/gitlab.git" log -1 --format=%s main)" = race ] || fail "a merge made during a push was lost"
run push || fail "push after a merge meanwhile: $(cat "$tmp/out")"

# The branch at work goes with it. One that was rewritten is refused, and main is sent all the same.
git switch -q -c topic
git commit -q --allow-empty -m one
run push && [ "$(git -C "$tmp/gitlab.git" rev-parse topic)" = "$(git rev-parse topic)" ] || fail "the branch was not sent: $(cat "$tmp/out")"
git commit -q --amend --allow-empty -m two
merged_in github rewritten
run push || fail "a rewritten branch made push fail: $(cat "$tmp/out")"
grep -q '^warning: main was sent' "$tmp/out" && git -C "$tmp/gitlab.git" merge-base --is-ancestor "$(git rev-parse origin/main)" main ||
  fail "a rewritten branch: main was not sent, or nothing says that the branch was not"
git switch -q main

# A name that is no commit is not a conflict.
if GITLAB_MAIN=mistyped run push; then fail "a commit that does not exist was sent"; fi
if grep -q 'both changed' "$tmp/out"; then fail "a mistyped GITLAB_MAIN is called a conflict"; fi

# Another commit than GitHub's.
git commit -q --allow-empty -m trial
GITLAB_MAIN=HEAD run push || fail "GITLAB_MAIN=HEAD: $(cat "$tmp/out")"
git -C "$tmp/gitlab.git" merge-base --is-ancestor "$(git rev-parse HEAD)" main || fail "the trial is not in GitLab's main"

# One that Argo CD could not follow any more.
before="$(ours)"
git switch -q -c astray
sed -i 's,repoURL:.*,repoURL: git://elsewhere/a2p,' platform/root.yaml
git commit -qam astray
if GITLAB_MAIN=HEAD run push; then fail "a commit whose root does not read GitLab was sent"; fi
[ "$(ours)" = "$before" ] || fail "a refused commit moved GitLab's main"
git switch -q main

# Backup, then a new GitLab filled from it.
# A relative name is relative to the caller.
before="$(ours)"
(cd "$tmp" && work/scripts/gitlab.sh backup main.bundle >"$tmp/out" 2>&1) || fail "backup: $(cat "$tmp/out")"
[ "$(git bundle list-heads "$tmp/main.bundle")" = "$before refs/remotes/gitlab/main" ] || fail "the backup is not GitLab's main"
mv "$tmp/gitlab.git" "$tmp/away.git"
if run backup "$tmp/none.bundle"; then fail "a backup of a GitLab that git cannot read ended with 0"; fi
rm -rf "$tmp/away.git"
git init -q --bare "$tmp/gitlab.git"
namespaces
: >"$tmp/live/groups"
if run push; then fail "a new GitLab was filled from GitHub although a cache lives"; fi
(cd "$tmp" && GITLAB_MAIN=main.bundle work/scripts/gitlab.sh push >"$tmp/out" 2>&1) || fail "push from the backup: $(cat "$tmp/out")"
[ "$(ours)" = "$before" ] || fail "GitLab's main is not the saved one"

# A conflict: nothing is sent, and the file is named.
merged_in gitlab platform/both here
merged_in github platform/both there
before="$(ours)"
if run push; then fail "a conflict was pushed"; fi
grep -qx platform/both "$tmp/out" || fail "the conflict is not named: $(cat "$tmp/out")"
[ "$(ours)" = "$before" ] || fail "a conflict moved GitLab's main"

# Argo CD's token.
value() { jq -r --arg key "$1" '.data[$key] | @base64d' "$tmp/secret"; }
run argocd || fail "argocd: $(cat "$tmp/out")"
[ "$(value url) $(value username) $(value password)" = "http://gitlab.gitlab.svc/root/a2p.git gitlab+deploy-token-1 gldt-secret-1" ] || fail "the Secret is not that of the token"
[ "$(cat "$tmp/tried")" = "gitlab+deploy-token-1 gldt-secret-1" ] || fail "the token was not tried from Argo CD"
grep -qE 'name=argocd --data scopes\[\]=read_repository --data expires_at=[0-9-]+ .*deploy_tokens$' "$tmp/calls" || fail "the token is not limited to read_repository"
run argocd --if-needed || fail "argocd --if-needed: $(cat "$tmp/out")"
[ "$(cat "$tmp/last")" = 1 ] || fail "a token that works was replaced"
run argocd || fail "rotation: $(cat "$tmp/out")"
[ "$(value password)/$(ls "$tmp/tokens")" = gldt-secret-2/2 ] || fail "after a rotation, the Secret or the tokens are wrong"
touch "$tmp/list-down"
if run argocd; then fail "a rotation that could not find the former token ended with 0"; fi
rm "$tmp/list-down"
run argocd && [ "$(value password)/$(ls "$tmp/tokens")" = gldt-secret-4/4 ] || fail "after a rotation that failed half way, the next one left a token"
touch "$tmp/unreadable"
if run argocd; then fail "a token that cannot read was accepted"; fi
[ "$(value password)/$(ls "$tmp/tokens")" = gldt-secret-4/4 ] || fail "a token that cannot read replaced the former, or was left"
rm "$tmp/unreadable"
# Within 30 days of its end, or revoked: replaced.
jq -c --arg e "$(date -u -d '+20 days' +%F)T00:00:00.000Z" '.expires_at = $e' "$tmp/tokens/4" >"$tmp/soon"
mv "$tmp/soon" "$tmp/tokens/4"
run argocd --if-needed && [ "$(value password)" = gldt-secret-6 ] || fail "a token that ends soon was kept: $(cat "$tmp/out")"
rm "$tmp/tokens/6"
echo '{"id": 99, "name": "other", "expires_at": null}' >"$tmp/tokens/99"
run argocd --if-needed && [ "$(value password)" = gldt-secret-7 ] || fail "a revoked token was kept: $(cat "$tmp/out")"
[ -e "$tmp/tokens/99" ] || fail "a token of someone else was deleted"

# Crossplane's token, and the numbers of what it made in the GitLab before this one.
patches() { grep -oE -- '(-n [a-z]+ patch|apply) .*' "$tmp/calls" | sed -E 's/ [a-z.]+gitlab.m.crossplane.io//; s/--type merge --patch //; s/ --force.*//' || true; }
# secret_in INSTALLED: run `secret` against a GitLab that was installed at that time.
secret_in() {
  echo "{\"created_at\": \"$1\"}" >"$tmp/user"
  : >"$tmp/calls"
  run secret
}
forgotten='-n a patch parent {"metadata": {"annotations": {"crossplane.io/external-name": null}}}
-n b patch child {"metadata": {"annotations": {"crossplane.io/external-name": null}}}
-n a patch parent --subresource status {"status": {"atProvider": null}}
-n b patch child --subresource status {"status": {"atProvider": null}}
-n a patch parent {"spec": {"forProvider": {"parentId": null}}}
-n b patch child {"spec": {"forProvider": {"parentId": null}}}
apply --server-side'
former=2026-01-01T09:00:00.123Z
other=2026-01-01T10:00:05.900Z
later=2026-01-01T10:00:06.100Z
# A Secret that does not say which GitLab it is for, as former versions made it.
echo '{}' >"$tmp/secret"
secret_in "$later" || fail "secret: $(cat "$tmp/out")"
[ "$(patches)" = "$forgotten" ] || fail "a Secret that names no GitLab: not every name, every status, every parent's number, then the token: $(patches)"
[ "$(value token)" = glpat-test ] || fail "Crossplane's Secret does not have the token, or has a newline"
secret_in "$later" && [ "$(patches)" = "apply --server-side" ] || fail "the same GitLab: numbers were forgotten: $(patches)"
# Another GitLab, and what was made in the same second or after stays.
secret_in "$other" && [ "$(patches)" = "$(grep -v '^-n a' <<<"$forgotten")" ] || fail "what was made in this GitLab lost its number: $(patches)"
echo '{}' >"$tmp/secret"
secret_in "$former" || fail "secret: $(cat "$tmp/out")"

# A patch that fails: the provider gets no token, and the next run does it all again.
touch "$tmp/child-fails" "$tmp/stays"
if secret_in "$later"; then fail "a number that could not be removed: secret ended with 0"; fi
[[ "$(patches)" != *apply* ]] || fail "the provider has the token although a number stays"
rm "$tmp/child-fails"
secret_in "$later" && [ "$(patches)" = "$forgotten" ] || fail "after a failure, the next run does not start again: $(patches)"
# One that is gone meanwhile is no failure.
echo '{}' >"$tmp/secret"
touch "$tmp/child-fails"
rm "$tmp/stays"
secret_in "$later" && [ "$(tail -n 1 <<<"$(patches)")" = "apply --server-side" ] || fail "a group deleted meanwhile made secret fail: $(cat "$tmp/out")"

# What was merged in GitLab comes back through a merge commit of GitHub: GitLab's main stays a first parent, where
# a2p-terraform finds what was removed. The files are GitHub's.
before="$(ours)"
git clone -q "$tmp/github.git" "$tmp/other"
git -C "$tmp/other" pull -q --no-rebase --no-ff --no-edit -X ours "$tmp/gitlab.git" main
git -C "$tmp/other" push -q origin main
rm -rf "$tmp/other"
git fetch -q origin
run push || fail "what came back: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" rev-parse main^1 main^2 'main^{tree}')" = "$before"$'\n'"$(git rev-parse origin/main 'origin/main^{tree}')" ] || fail "GitLab's main is no first parent any more"

if grep -qE 'gldt-|glpat-|glrt-' "$tmp/calls" "$tmp/out"; then fail "a token is on a command line or in the output"; fi
echo "gitlab_test: ok"
