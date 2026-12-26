#!/bin/bash
# Self-test of trim.sh's keep rules, in a throwaway repository and build cache.
# It calls --apply, so trim() refuses to run unless the current repository and
# the cache are both under this test's own temporary directory.
set -euo pipefail

# GNU find, touch and df, as in the cloud session: elsewhere the test says so and passes.
[ "$(uname -s)" = Linux ] || { echo "skip trim_test.sh: it needs GNU find, touch and df"; exit 0; }

script="$(cd "$(dirname "$0")" && pwd -P)/trim.sh"
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t

tmp="$(mktemp -d)"
tmp="$(cd "$tmp" && pwd -P)"
trap 'rm -rf "$tmp"' EXIT
export GOCACHE="$tmp/cache"
export XDG_CACHE_HOME="$tmp/xdg"

ok() { echo "ok   $*"; }
fail() {
  echo "FAIL $*" >&2
  printf '%s\n' "${out:-}" >&2
  exit 1
}

# trim.sh, only inside the temporary directory; its output goes to $out.
trim() {
  case "$(git rev-parse --show-toplevel)" in "$tmp"/*) ;; *) fail "not in a temporary repository: $PWD" ;; esac
  case "$(git rev-parse --path-format=absolute --git-common-dir)" in "$tmp"/*) ;; *) fail "not a temporary repository: $PWD" ;; esac
  case "$(go env GOCACHE)" in "$tmp"/*) ;; *) fail "not a temporary build cache" ;; esac
  case "$XDG_CACHE_HOME" in "$tmp"/*) ;; *) fail "not a temporary cache directory" ;; esac
  out="$("$script" "$@")" || fail "trim.sh $* failed"
}

said() { grep -qxF -- "$1" <<<"$out" || fail "missing line: $1"; }
kept() {
  said "keep    $tmp/$1: $2"
  ok "kept $1: $2"
}
state() {
  git worktree list --porcelain
  git branch --format='branch %(refname:short)'
  find "$GOCACHE" -type f | sort
}
old_entry() { touch -d '3 hours ago' "$GOCACHE/0a/old"; }

git init -q -b shared "$tmp/main"
cd "$tmp/main"
echo ignored >.gitignore
git add .gitignore
git commit -qm init
for n in merged-old dirty untracked unmerged locked current detached ignored-recent; do
  git worktree add -q -b "$n" "$tmp/$n"
done
echo x >>"$tmp/dirty/.gitignore"
touch "$tmp/untracked/new"
(cd "$tmp/unmerged" && touch u && git add u && git commit -qm u)
git worktree lock "$tmp/locked"
git -C "$tmp/detached" checkout -q --detach
find "$tmp" -mindepth 1 -exec touch -h -d '10 hours ago' {} +
# As a worker that has just started: clean, "merged", new.
git worktree add -q -b merged-new "$tmp/merged-new"
touch "$tmp/ignored-recent/ignored"

mkdir -p "$GOCACHE/fuzz"
cd "$tmp/current"
trim --cache-only
said "build cache $GOCACHE: would remove 0 entries unused for 120 minutes"
ok "a cache without hex directories is accepted"

mkdir -p "$GOCACHE/0a"
touch "$GOCACHE/0a/new"
touch -d '3 hours ago' "$GOCACHE/README" "$GOCACHE/fuzz/corpus"
old_entry

before="$(state)"
trim
[ "$(state)" = "$before" ] || fail "print mode changed something"
ok "print mode removes no worktree, branch or cache file"
said "build cache $GOCACHE: would remove 1 entries unused for 120 minutes"
ok "print mode counts only the old entry in a hex directory"
said "would remove  $tmp/merged-old: merged-old is merged into shared, clean, idle 6 hours"
ok "would remove merged-old"
kept main "main checkout"
kept current "current worktree"
kept locked "locked"
kept detached "detached HEAD"
kept unmerged "branch unmerged is not merged into shared"
kept dirty "uncommitted or untracked files"
kept untracked "uncommitted or untracked files"
kept merged-new "modified in the last 6 hours"
kept ignored-recent "modified in the last 6 hours"

# The packages of backstage/: every link to them goes, or none.
packages="$XDG_CACHE_HOME/a2p/yarn"
said "packages of backstage/ $packages: none"
for at in "$packages" "$tmp/main/backstage/node_modules" "$tmp/current/backstage/node_modules"; do
  mkdir -p "$at" && touch "$at/file"
done
echo backstage >>"$(git rev-parse --git-common-dir)/info/exclude"
trim --apply --hours 11
said "packages of backstage/ $packages: used in the last 120 minutes"
touch -d '3 hours ago' "$packages"
trim
said "packages of backstage/ $packages: would remove them, unused for 120 minutes"
trim --apply --cache-only
[ -f "$packages/file" ] && [ -f "$tmp/main/backstage/node_modules/file" ] && [ -f "$tmp/current/backstage/node_modules/file" ] \
  || fail "packages removed by --cache-only, when printing or while in use"
ok "the packages of backstage/ stay while in use, when printing and with --cache-only"
trim --apply --hours 11
said "packages of backstage/ $packages: removed, unused for 120 minutes"
[ ! -e "$packages" ] && [ ! -e "$tmp/main/backstage/node_modules" ] && [ ! -e "$tmp/current/backstage/node_modules" ] \
  || fail "packages of backstage/ are left"
ok "--apply removes the packages of backstage/ from the cache and every worktree"

worktrees="$(git worktree list --porcelain)"
branches="$(git branch --format='%(refname:short)')"
trim --apply --cache-only
[ "$(git worktree list --porcelain)" = "$worktrees" ] || fail "--cache-only removed a worktree"
ok "--apply --cache-only removes no worktree"

old_entry
trim --apply --hours 11
[ "$(git worktree list --porcelain)" = "$worktrees" ] || fail "--hours 11 removed a worktree"
kept merged-old "modified in the last 11 hours"

old_entry
files="$(find "$GOCACHE" -type f ! -path "$GOCACHE/0a/old" | sort)"
trim --apply
[ "$(find "$GOCACHE" -type f | sort)" = "$files" ] || fail "--apply did not remove exactly the old entry"
ok "--apply removes exactly the old cache entry; the root file and fuzz/ survive"
left="$(git worktree list --porcelain | sed -n 's/^worktree //p' | sort)"
want="$(sed -n 's/^worktree //p' <<<"$worktrees" | grep -vxF "$tmp/merged-old" | sort)"
[ "$left" = "$want" ] && [ ! -e "$tmp/merged-old" ] || fail "--apply did not remove exactly merged-old"
ok "--apply removes exactly merged-old"
[ "$(git branch --format='%(refname:short)')" = "$branches" ] || fail "a branch is gone"
ok "every branch survives"
