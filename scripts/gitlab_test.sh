#!/usr/bin/env bash
# Self-test of scripts/gitlab.sh push, backup, argocd and secret, with local repositories in the place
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
  *"get crd"*) [ ! -e "$T/crd-down" ] || exit 1; printf 'customresourcedefinition.apiextensions.k8s.io/%s\n' applications.argoproj.io groups.groups.gitlab.m.crossplane.io runners.instance.gitlab.m.crossplane.io ;;
  *"get applications"*) cat "$T/live/applications" ;;
  *"get runners"*) made c runner "$(cat "$T/runner")" ;;
  *"get groups.groups.gitlab.m.crossplane.io --all"*) (made a parent 2026-01-01T10:00:05Z; made b child) | jq -s '{items: map(.items[])}' ;;
  *" get groups.groups.gitlab.m.crossplane.io child --ignore-not-found"*) [ ! -e "$T/stays" ] || echo child ;;
  *patch*child*) [ ! -e "$T/child-fails" ] ;;
  *"get groups"*) cat "$T/live/groups" ;;
  *"get secret a2p-repository"* | *"get secret gitlab-token"*) cat "$T/secret" ;;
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
echo namespace/a2p-ns-team >"$tmp/live/namespaces"
# With the parents, which are no request: a2p-redis has the prefix of a redis but for its hyphen, and
# a2p-attachments that of an attachment. A redis can have the name of an attachment's Application, or
# that of a postgresql's, and a postgresql that of an attachment's. A mysql, a rabbitmq and a kafka
# likewise, and each of the others that of a mysql's, a rabbitmq's or a kafka's.
printf 'application.argoproj.io/%s\n' a2p-caches a2p-cache-hot a2p-redis a2p-redis-orders a2p-redis-a2p-att-x \
  a2p-redis-a2p-pg-y a2p-postgresql a2p-pg-ledger a2p-pg-a2p-att-z a2p-rabbitmq a2p-rmq-jobs a2p-rmq-a2p-att-r \
  a2p-rmq-a2p-pg-p a2p-redis-a2p-rmq-q a2p-pg-a2p-rmq-o \
  a2p-mysql a2p-mysql-shop a2p-mysql-a2p-att-w a2p-mysql-a2p-pg-v a2p-redis-a2p-mysql-u a2p-pg-a2p-mysql-t a2p-cache-a2p-mysql-s \
  a2p-kafka a2p-kafka-events a2p-kafka-a2p-att-n a2p-kafka-a2p-pg-m a2p-kafka-a2p-rmq-l a2p-kafka-a2p-mysql-k \
  a2p-redis-a2p-kafka-j a2p-pg-a2p-kafka-i a2p-mysql-a2p-kafka-h a2p-rmq-a2p-kafka-g a2p-cache-a2p-kafka-f \
  a2p-attachments a2p-att-orders-team a2p-att-a2p-kafka-e >"$tmp/live/applications"
echo group.groups.gitlab.m.crossplane.io/a2p-group-crew >"$tmp/live/groups"
if run push; then fail "an empty GitLab was filled without the files of what lives"; fi
for file in terraform/platform/capacity/team.json platform/a2p-caches/hot.json platform/a2p-redis/orders.json platform/a2p-redis/a2p-att-x.json \
  platform/a2p-redis/a2p-pg-y.json platform/a2p-postgresql/ledger.json platform/a2p-postgresql/a2p-att-z.json \
  platform/a2p-mysql/shop.json platform/a2p-mysql/a2p-att-w.json platform/a2p-mysql/a2p-pg-v.json platform/a2p-redis/a2p-mysql-u.json \
  platform/a2p-postgresql/a2p-mysql-t.json platform/a2p-caches/a2p-mysql-s.json \
  platform/a2p-rabbitmq/jobs.json platform/a2p-rabbitmq/a2p-att-r.json platform/a2p-rabbitmq/a2p-pg-p.json platform/a2p-redis/a2p-rmq-q.json \
  platform/a2p-postgresql/a2p-rmq-o.json \
  platform/a2p-kafka/events.json platform/a2p-kafka/a2p-att-n.json platform/a2p-kafka/a2p-pg-m.json platform/a2p-kafka/a2p-rmq-l.json \
  platform/a2p-kafka/a2p-mysql-k.json platform/a2p-redis/a2p-kafka-j.json platform/a2p-postgresql/a2p-kafka-i.json \
  platform/a2p-mysql/a2p-kafka-h.json platform/a2p-rabbitmq/a2p-kafka-g.json platform/a2p-caches/a2p-kafka-f.json \
  platform/a2p-attachments/a2p-kafka-e.json platform/a2p-attachments/orders-team.json platform/a2p-groups/crew.json; do
  grep -qx "$file" "$tmp/out" || fail "the refusal does not name $file: $(cat "$tmp/out")"
done
if grep -E '^platform/a2p-(caches|redis|postgresql|mysql|rabbitmq|kafka|attachments)/?\.json$' "$tmp/out"; then fail "the refusal takes a parent Application for a request"; fi
if grep -xE 'platform/a2p-attachments/[xzrwn]\.json|platform/a2p-postgresql/[ypvm]\.json|platform/a2p-rabbitmq/[qol]\.json|platform/a2p-mysql/[utsk]\.json|platform/a2p-kafka/[jihgfe]\.json' "$tmp/out"; then
  fail "the refusal takes a redis, a postgresql, a mysql, a rabbitmq or a kafka for an attachment, or one service for another"
fi
# The cache alone from here on: it is the one that GitLab's main gets below.
echo application.argoproj.io/a2p-cache-hot >"$tmp/live/applications"
if ours; then fail "a refused push filled GitLab"; fi
touch "$tmp/cluster-down"
if run push; then fail "an empty GitLab was filled although the cluster could not be read"; fi
rm "$tmp/cluster-down"
touch "$tmp/crd-down"
: >"$tmp/live/namespaces"
if run push; then fail "an empty GitLab was filled although what Argo CD has could not be read"; fi
rm "$tmp/crd-down"
echo namespace/a2p-ns-team >"$tmp/live/namespaces"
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
echo namespace/other >"$tmp/live/namespaces"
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
# The runner is never of a former GitLab here: it keeps its number each time but the last.
echo 2026-01-01T10:00:07Z >"$tmp/runner"
# A Secret that does not say which GitLab it is for, as former versions made it.
echo '{}' >"$tmp/secret"
secret_in "$later" || fail "secret: $(cat "$tmp/out")"
[ "$(patches)" = "$forgotten" ] || fail "a Secret that names no GitLab: not every name, every status, every parent's number, then the token: $(patches)"
[ "$(value token)" = glpat-test ] || fail "Crossplane's Secret does not have the token, or has a newline"
secret_in "$later" && [ "$(patches)" = "apply --server-side" ] || fail "the same GitLab: numbers were forgotten: $(patches)"
# Another GitLab, and what was made in the same second or after stays.
secret_in "$other" && [ "$(patches)" = "$(grep -v '^-n a' <<<"$forgotten")" ] || fail "what was made in this GitLab lost its number: $(patches)"
echo '{}' >"$tmp/secret"
echo 2025-12-31T00:00:00Z >"$tmp/runner"
secret_in "$former" || fail "secret: $(cat "$tmp/out")"
grep -q -- '-n c patch runner' <<<"$(patches)" || fail "a runner of the former GitLab kept its number: $(patches)"
if grep -q -- '-n c patch runner.*parentId' <<<"$(patches)"; then fail "a runner has no parent"; fi

# A patch that fails: the provider gets no token, and the next run does it all again.
touch "$tmp/child-fails" "$tmp/stays"
echo 2026-01-01T10:00:07Z >"$tmp/runner"
if secret_in "$later"; then fail "a number that could not be removed: secret ended with 0"; fi
[[ "$(patches)" != *apply* ]] || fail "the provider has the token although a number stays"
rm "$tmp/child-fails"
secret_in "$later" && [ "$(patches)" = "$forgotten" ] || fail "after a failure, the next run does not start again: $(patches)"
# One that is gone meanwhile is no failure.
echo '{}' >"$tmp/secret"
touch "$tmp/child-fails"
rm "$tmp/stays"
secret_in "$later" && [ "$(tail -n 1 <<<"$(patches)")" = "apply --server-side" ] || fail "a group deleted meanwhile made secret fail: $(cat "$tmp/out")"

if grep -qE 'gldt-|glpat-' "$tmp/calls" "$tmp/out"; then fail "a token is on a command line or in the output"; fi
echo "gitlab_test: ok"
