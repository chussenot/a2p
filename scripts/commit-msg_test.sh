#!/bin/bash
# Self-test of .beads/hooks/commit-msg in a throwaway repository: a message CI's commit
# check refuses is refused when the commit is made, and a merge commit passes. Only that
# hook is installed there, not the ones bd manages.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd -P)"
# Without cog the hook lets every message through, and this test would blame the hook.
command -v cog >/dev/null || { echo "commit-msg_test.sh: cog is not on PATH (mise install)" >&2; exit 1; }
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE
unset PACT_AGENT BEADS_ACTOR CLAUDECODE # the caller may be an agent; the test says who commits
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
git init -q -b main "$tmp/repo"
cd "$tmp/repo"
# In the repository's config, where cog reads it: an identity from the environment is enough
# for git and not for cog, which stops without one (a hosted runner has no other).
git config user.name t
git config user.email t@t
cp "$root/.beads/hooks/commit-msg" .git/hooks/commit-msg
cp "$root/cog.toml" .
mkdir scripts && cp "$root/scripts/agent-env.sh" scripts/
git add scripts

# One file a branch, so that the merge below has no conflict.
commit() {
  f="$(git branch --show-current)"
  echo "$1" >>"$f" && git add "$f" && git commit -q -m "$1" 2>/dev/null
}
accepted() {
  commit "$1" || { echo "FAIL refused: $1" >&2; exit 1; }
  echo "ok   accepted: $1"
}
refused() {
  if commit "$1"; then
    echo "FAIL accepted: $1" >&2
    exit 1
  fi
  echo "ok   refused: $1"
}

accepted 'feat: first'
refused 'Revert "feat: first"'
refused 'some words'
accepted 'revert: feat: first'
git checkout -q -b side
accepted 'docs: on a side branch'
git checkout -q main
accepted 'test: on main'
git merge -q --no-ff --no-edit side 2>/dev/null || { echo 'FAIL refused: a merge commit' >&2; exit 1; }
echo 'ok   accepted: a merge commit'
[ "$(git log --oneline | wc -l)" = 5 ] || { echo 'FAIL: not the five commits expected' >&2; exit 1; }

# An agent's commit is signed with its name, once; a person's is not.
signed() {
  got="$(git log -1 --format='%(trailers:key=Pact-Agent,valueonly,separator=%x2C)')"
  [ "$got" = "$1" ] || { echo "FAIL: signed '$got', not '$1'" >&2; exit 1; }
  echo "ok   signed: '$1'"
}
signed ''
export CLAUDECODE=1
accepted 'test: by the orchestrator'
signed orchestrator
echo x >>main && git commit -q -a -m 'test: signed by hand' --trailer Pact-Agent=bob 2>/dev/null
signed bob
git commit -q --amend --no-edit 2>/dev/null
signed bob
git worktree add -q -b wt .claude/worktrees/agent-a1b2
(cd .claude/worktrees/agent-a1b2 && accepted 'test: by a subagent' && signed agent-a1b2)
git merge -q --no-ff --no-edit wt 2>/dev/null
signed orchestrator

# A cog that stops says nothing of the message: the hook lets the commit through and says so.
mkdir "$tmp/bin"
printf '#!/bin/sh\necho stopped\nexit 134\n' >"$tmp/bin/cog"
chmod +x "$tmp/bin/cog"
echo 'some words' >"$tmp/msg"
note="$(PATH="$tmp/bin:$PATH" .git/hooks/commit-msg "$tmp/msg" 2>&1)" || { echo 'FAIL refused: a message cog could not check' >&2; exit 1; }
case "$note" in
*'not checked'*) echo 'ok   accepted, with a notice: a message cog could not check' ;;
*) echo 'FAIL: no notice that the message is not checked' >&2; exit 1 ;;
esac
