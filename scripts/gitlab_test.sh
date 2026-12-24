#!/usr/bin/env bash
# Self-test of `scripts/gitlab.sh pull` and `push`, with local repositories in the place of
# GitHub and GitLab: what was merged on both sides ends up on both.
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "gitlab_test: $*" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Stand-ins: the cluster's address, and an API that records its calls and accepts them all.
mkdir "$tmp/bin"
printf '#!/bin/sh\necho 192.0.2.1\n' >"$tmp/bin/docker"
printf '#!/bin/sh\ncat >/dev/null\necho "$*" >>"%s/calls"\n' "$tmp" >"$tmp/bin/curl"
chmod +x "$tmp/bin/"*
export PATH="$tmp/bin:$PATH" HOME="$tmp" XDG_CONFIG_HOME="$tmp/config" GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1
unset KIND_CLUSTER
mkdir -p "$tmp/config/a2p"
echo glpat-test >"$tmp/config/a2p/gitlab-token"
git config --global user.name test
git config --global user.email test@example.com
git config --global init.defaultBranch main
git config --global protocol.file.allow always
git config --global "url.$tmp/gitlab.git.insteadOf" http://192.0.2.1:30080/root/a2p.git

git init -q --bare "$tmp/github.git"
git init -q --bare "$tmp/gitlab.git"
git init -q "$tmp/work"
mkdir "$tmp/work/scripts"
cp scripts/gitlab.sh "$tmp/work/scripts/"
cd "$tmp/work"
git add .
git commit -qm start
git remote add origin "$tmp/github.git"
git push -q origin main
run() { scripts/gitlab.sh "$@" >"$tmp/out" 2>&1; }
# merged_in REPOSITORY FILE: a commit made on the main of another repository.
merged_in() {
  git clone -q "$tmp/$1.git" "$tmp/other"
  touch "$tmp/other/$2"
  git -C "$tmp/other" add "$2"
  git -C "$tmp/other" commit -qm "$2" --author "alice <alice@a2p.invalid>"
  git -C "$tmp/other" push -q origin main
  rm -rf "$tmp/other"
}

run push || fail "push to an empty project: $(cat "$tmp/out")"
grep -q 'squash_option=never' "$tmp/calls" || fail "push does not forbid squashing"
if run pull; then fail "pull works on main"; fi

# Both sides moved.
merged_in gitlab request
merged_in github work
git fetch -q origin
before="$(git -C "$tmp/gitlab.git" for-each-ref)"
if run push; then fail "push works although GitLab is ahead"; fi
grep -q 'scripts/gitlab.sh pull' "$tmp/out" || fail "push does not name pull: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" for-each-ref)" = "$before" ] || fail "a refused push changed GitLab"

git switch -q -c back origin/main
run pull || fail "pull: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" rev-parse back)" = "$(git rev-parse HEAD)" ] || fail "pull did not push the branch to GitLab"

# Nothing new.
before="$(git for-each-ref; git -C "$tmp/gitlab.git" for-each-ref)"
run pull || fail "second pull: $(cat "$tmp/out")"
[ "$(git for-each-ref; git -C "$tmp/gitlab.git" for-each-ref)" = "$before" ] || fail "a second pull changed something"

# The pull request, merged with a merge commit as scripts/automerge.sh does.
git switch -q --detach origin/main
git merge -q --no-ff -m "Merge pull request" back
git push -q origin HEAD:main
git switch -q back
[ -f request ] && [ -f work ] || fail "a side is missing"
[ "$(git log -1 --format=%an origin/main -- request)" = alice ] || fail "the author of the request is lost"
run push || fail "push after the pull request: $(cat "$tmp/out")"
[ "$(git -C "$tmp/gitlab.git" rev-parse main)" = "$(git -C "$tmp/github.git" rev-parse main)" ] || fail "the two main differ"

# Only GitLab moved: a fast-forward, without a merge commit.
merged_in gitlab second
git switch -q -c again origin/main
run pull || fail "pull by fast-forward: $(cat "$tmp/out")"
[ "$(git rev-parse HEAD)" = "$(git -C "$tmp/gitlab.git" rev-parse main)" ] || fail "pull did not fast-forward"
echo "gitlab_test: ok"
