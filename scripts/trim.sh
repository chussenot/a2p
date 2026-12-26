#!/bin/bash
# Free the disk a session of many worktrees fills : Go build cache
# entries unused for 120 minutes, the packages of backstage/ when no worktree used them
# for 120 minutes, and finished git worktrees. Prints only, unless --apply. Never `go clean -cache`: it removes entries that running builds use. Of the
# cache, only its entries (the two-hex-digit directories) are touched: the fuzz
# corpus in fuzz/ and any other file stay.
#
# usage: trim.sh [--apply] [--cache-only] [--hours N] [--branch NAME]
#   --cache-only   only the Go build cache
#   --hours N      a worktree touched in the last N hours is kept (default 6)
#   --branch NAME  the shared branch (default: the main checkout's branch)
set -euo pipefail

apply=0 cache_only=0 hours=6 shared=""
while [ $# -gt 0 ]; do
  case "$1" in
    --apply) apply=1 ;;
    --cache-only) cache_only=1 ;;
    --hours) hours="${2:?--hours needs a number}"; shift ;;
    --branch) shared="${2:?--branch needs a name}"; shift ;;
    *) echo "trim.sh: unknown argument: $1" >&2; exit 2 ;;
  esac
  shift
done
case "$hours" in "" | *[!0-9]*) echo "trim.sh: --hours needs a whole number" >&2; exit 2 ;; esac

# Go refreshes the mtime of an entry it uses at most hourly, so 120 minutes
# keeps everything a running build needs.
cache="$(go env GOCACHE)"
entries=("$cache"/[0-9a-f][0-9a-f])
# With no match the pattern stays as it is, and is not a directory.
[ -d "${entries[0]}" ] || entries=()
old=0
if [ "${#entries[@]}" -gt 0 ]; then
  if [ "$apply" = 1 ]; then
    # A concurrent trim or build may remove a file first; that is not a failure.
    find "${entries[@]}" -type f -mmin +120 -delete || true
  else
    old="$(find "${entries[@]}" -type f -mmin +120 | wc -l)"
  fi
fi
if [ "$apply" = 1 ]; then
  echo "build cache $cache: removed entries unused for 120 minutes"
else
  echo "build cache $cache: would remove $old entries unused for 120 minutes"
fi

worktrees() {
  # One line per worktree: path, branch ("-" if detached), locked (0/1).
  git worktree list --porcelain | awk '
    /^worktree / { path = substr($0, 10); branch = "-"; locked = 0 }
    /^branch /   { branch = substr($0, 19) }
    /^locked/    { locked = 1 }
    /^$/         { printf "%s\t%s\t%d\n", path, branch, locked }'
}

# Why the worktree stays; prints nothing when it may be removed.
keep_reason() {
  local path="$1" branch="$2" locked="$3" gitdir recent status
  [ "$path" != "$main" ] || { echo "main checkout"; return; }
  [ "$path" != "$current" ] || { echo "current worktree"; return; }
  [ "$locked" = 0 ] || { echo "locked"; return; }
  [ -d "$path" ] || { echo "directory is missing"; return; }
  [ "$branch" != - ] || { echo "detached HEAD"; return; }
  git merge-base --is-ancestor "refs/heads/$branch" "refs/heads/$shared" 2>/dev/null \
    || { echo "branch $branch is not merged into $shared"; return; }
  # A worker that has just started is clean and "merged": age is what protects
  # it. Checked before `git status`, and any failure here keeps the worktree.
  gitdir="$(git -C "$path" rev-parse --absolute-git-dir)" || { echo "no git metadata"; return; }
  # Not the metadata directory's own mtime: a passing lock file (any `git status`
  # run there) bumps it. Every file git writes in it still counts.
  recent="$(find "$path" "$gitdir" -mmin "-$((hours * 60))" ! -path "$gitdir" -print -quit)" || { echo "cannot read it"; return; }
  [ -z "$recent" ] || { echo "modified in the last $hours hours"; return; }
  # No optional locks: status must not rewrite the index and make it recent.
  status="$(git --no-optional-locks -C "$path" status --porcelain --untracked-files=normal)" \
    || { echo "git status failed"; return; }
  [ -z "$status" ] || { echo "uncommitted or untracked files"; return; }
}

if [ "$cache_only" = 0 ]; then
  list="$(worktrees)"

  # The packages of backstage/ are one copy of each file, linked from every worktree: only
  # removing all the links frees them. `mise run lint` and `test` touch the directory
  # (YARN_GLOBAL_FOLDER in mise.toml) before they use it, and install what is not there.
  packages="${XDG_CACHE_HOME:-$HOME/.cache}/a2p/yarn"
  if [ ! -d "$packages" ]; then
    echo "packages of backstage/ $packages: none"
  elif [ -z "$(find "$packages" -maxdepth 0 -mmin +120)" ]; then
    echo "packages of backstage/ $packages: used in the last 120 minutes"
  elif [ "$apply" = 0 ]; then
    echo "packages of backstage/ $packages: would remove them, unused for 120 minutes"
  else
    while IFS=$'\t' read -r path _; do rm -rf "$path/backstage/node_modules"; done <<<"$list"
    rm -rf "$packages"
    echo "packages of backstage/ $packages: removed, unused for 120 minutes"
  fi

  IFS=$'\t' read -r main main_branch _ <<<"$list"
  current="$(git rev-parse --show-toplevel)"
  shared="${shared:-$main_branch}"
  git rev-parse --verify --quiet "refs/heads/$shared" >/dev/null \
    || { echo "trim.sh: no shared branch '$shared'; pass --branch" >&2; exit 2; }
  while IFS=$'\t' read -r path branch locked; do
    reason="$(keep_reason "$path" "$branch" "$locked")"
    if [ -n "$reason" ]; then
      echo "keep    $path: $reason"
    elif [ "$apply" = 0 ]; then
      echo "would remove  $path: $branch is merged into $shared, clean, idle $hours hours"
    # Without --force, git itself refuses a dirty or locked worktree.
    elif git worktree remove "$path"; then
      echo "removed $path: $branch is merged into $shared, clean, idle $hours hours"
    else
      echo "keep    $path: git worktree remove refused"
    fi
  done <<<"$list"
fi

df -h --output=avail / | awk 'NR == 2 { print "free space on /: " $1 }'
