#!/usr/bin/env bash
# Self-test of scripts/gitlab.sh push, backup and argocd, with local repositories in the place
# of GitHub and GitLab, and stand-ins for the cluster and GitLab's API.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "gitlab_test: $*" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

mkdir "$tmp/bin"
printf '#!/bin/sh\necho 192.0.2.1\n' >"$tmp/bin/docker"
# GitLab's API: records each call, keeps the deploy tokens as files, accepts the rest.
cat >"$tmp/bin/curl" <<'SH'
#!/bin/bash
cat >/dev/null
echo "curl $*" >>"$T/calls"
case "$*" in
  *deploy_tokens/*DELETE* | *DELETE*deploy_tokens/*) rm "$T/tokens/$(grep -oE 'deploy_tokens/[0-9]+' <<<"$*" | cut -d/ -f2)" ;;
  *name=argocd*)
    id=$(($(cat "$T/last") + 1)); echo "$id" >"$T/last"
    expires="$(grep -oE 'expires_at=[0-9-]+' <<<"$*" | cut -d= -f2)"
    jq -cn --argjson id "$id" --arg e "${expires}T00:00:00.000Z" '{id: $id, name: "argocd", username: "gitlab+deploy-token-\($id)", expires_at: $e}' >"$T/tokens/$id"
    jq -c --arg t "gldt-secret-$id" '. + {token: $t}' "$T/tokens/$id" ;;
  *deploy_tokens*) cat "$T"/tokens/* | jq -cs . ;;
esac
SH
# The cluster: what lives in it, the Secret, and a repository server that reads or does not.
cat >"$tmp/bin/kubectl" <<'SH'
#!/bin/bash
echo "kubectl $*" >>"$T/calls"
[ ! -e "$T/cluster-down" ] || exit 1
case "$*" in
  *"get namespaces"*) cat "$T/live/namespaces" ;;
  *"get crd"*) echo crd ;;
  *"get applications"*) cat "$T/live/applications" ;;
  *"get groups"*) cat "$T/live/groups" ;;
  *"get secret a2p-repository"*) cat "$T/secret" ;;
  *exec*) read -r user && read -r token && echo "$user $token" >"$T/tried" && [ ! -e "$T/unreadable" ] ;;
  *"apply --server-side"*) cat >"$T/secret" ;;
esac
SH
chmod +x "$tmp/bin/"*
export T="$tmp" PATH="$tmp/bin:$PATH" HOME="$tmp" XDG_CONFIG_HOME="$tmp/config" GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1
unset KIND_CLUSTER GITLAB_MAIN
mkdir -p "$tmp/config/a2p" "$tmp/tokens" "$tmp/live"
touch "$tmp/calls" "$tmp/secret" "$tmp/live/namespaces" "$tmp/live/applications" "$tmp/live/groups"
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
mkdir -p "$tmp/work/scripts" "$tmp/work/platform" "$tmp/work/terraform"
cp scripts/gitlab.sh "$tmp/work/scripts/"
cp platform/root.yaml "$tmp/work/platform/"
touch "$tmp/work/.gitlab-ci.yml" "$tmp/work/terraform/main.tf"
# What it is given to load, and where GitLab's main was at that time.
cat >"$tmp/work/scripts/platform.sh" <<'SH'
#!/bin/bash
echo "$1 $(ls "$2/platform" | tr '\n' ' ')main=$(git --git-dir="$T/gitlab.git" rev-parse -q --verify main)" >>"$T/loads"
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
echo namespace/a2p-ns-team >"$tmp/live/namespaces"
echo application.argoproj.io/a2p-cache-hot >"$tmp/live/applications"
echo group.groups.gitlab.m.crossplane.io/a2p-group-crew >"$tmp/live/groups"
if run push; then fail "an empty GitLab was filled without the files of what lives"; fi
for file in terraform/platform/capacity/team.json platform/a2p-caches/hot.json platform/a2p-groups/crew.json; do
  grep -qx "$file" "$tmp/out" || fail "the refusal does not name $file: $(cat "$tmp/out")"
done
if ours; then fail "a refused push filled GitLab"; fi
touch "$tmp/cluster-down"
if run push; then fail "an empty GitLab was filled although the cluster could not be read"; fi
rm "$tmp/cluster-down"
run push --accept-removal || fail "push --accept-removal: $(cat "$tmp/out")"
[ "$(ours)" = "$(git rev-parse origin/main)" ] || fail "GitLab was not filled"
grep -q 'squash_option=never' "$tmp/calls" || fail "push does not forbid squashing"
[ "$(cat "$tmp/loads")" = "load root.yaml main=" ] || fail "the images were not loaded before main moved: $(cat "$tmp/loads")"

# Only GitHub moved: a fast-forward. Nothing to load, as the platform did not change.
merged_in github work
run push || fail "fast-forward: $(cat "$tmp/out")"
[ "$(ours)" = "$(git rev-parse origin/main)" ] || fail "GitLab's main is not GitHub's"
[ "$(wc -l <"$tmp/loads")" = 1 ] || fail "images were loaded for a commit that changes none"

# Only GitLab moved: nothing to do, and the request stays.
merged_in gitlab platform/a2p-caches/hot.json
before="$(ours)"
run push || fail "nothing new: $(cat "$tmp/out")"
[ "$(ours)" = "$before" ] || fail "a push without anything new moved GitLab's main"

# Both moved: a merge commit in GitLab, whose first parent is GitLab's main; GitHub is not touched.
merged_in github platform/new.yaml
github="$(git rev-parse origin/main)"
status="$(git status --porcelain; git rev-parse HEAD)"
run push || fail "merge: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" rev-parse main^1 main^2)" = "$before"$'\n'"$github" ] || fail "GitLab's main is not a merge of the two"
[ "$(git -C "$tmp/github.git" rev-parse main)" = "$github" ] || fail "GitHub's main moved"
[ "$(git status --porcelain; git rev-parse HEAD)" = "$status" ] || fail "push touched the work tree"
grep -q "new.yaml.* main=$before\$" "$tmp/loads" || fail "the images of the merge were not loaded before main moved: $(cat "$tmp/loads")"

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
run backup "$tmp/main.bundle" || fail "backup: $(cat "$tmp/out")"
rm -rf "$tmp/gitlab.git"
git init -q --bare "$tmp/gitlab.git"
echo namespace/other >"$tmp/live/namespaces"
: >"$tmp/live/groups"
if run push; then fail "a new GitLab was filled from GitHub although a cache lives"; fi
GITLAB_MAIN="$tmp/main.bundle" run push || fail "push from the backup: $(cat "$tmp/out")"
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
touch "$tmp/unreadable"
if run argocd; then fail "a token that cannot read was accepted"; fi
[ "$(value password)/$(ls "$tmp/tokens")" = gldt-secret-2/2 ] || fail "a token that cannot read replaced the former, or was left"
rm "$tmp/unreadable"
# Within 30 days of its end, or revoked: replaced.
jq -c --arg e "$(date -u -d '+20 days' +%F)T00:00:00.000Z" '.expires_at = $e' "$tmp/tokens/2" >"$tmp/soon"
mv "$tmp/soon" "$tmp/tokens/2"
run argocd --if-needed && [ "$(value password)" = gldt-secret-4 ] || fail "a token that ends soon was kept: $(cat "$tmp/out")"
rm "$tmp/tokens/4"
echo '{"id": 99, "name": "other", "expires_at": null}' >"$tmp/tokens/99"
run argocd --if-needed && [ "$(value password)" = gldt-secret-5 ] || fail "a revoked token was kept: $(cat "$tmp/out")"
[ -e "$tmp/tokens/99" ] || fail "a token of someone else was deleted"

if grep -qE 'gldt-|glpat-' "$tmp/calls" "$tmp/out"; then fail "a token is on a command line or in the output"; fi
echo "gitlab_test: ok"
