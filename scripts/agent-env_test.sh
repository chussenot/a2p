#!/usr/bin/env bash
# Self-test of scripts/agent-env.sh: who pact, beads and recount are told is acting.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# expect CHECKOUT PACT_AGENT WANT [CLAUDECODE]: what a checkout at that path declares.
expect() {
  local got
  mkdir -p "$tmp/$1/scripts"
  cp -f "$here/agent-env.sh" "$tmp/$1/scripts/"
  # shellcheck disable=SC2016 # expanded by the inner shell
  got="$(env -u BEADS_ACTOR -u PACT_HARNESS_SUBAGENT PACT_AGENT="$2" CLAUDECODE="${4:-}" bash -euc \
    '. "$1/scripts/agent-env.sh"; echo "${PACT_AGENT:-}|${BEADS_ACTOR:-}|${PACT_HARNESS_SUBAGENT:-}"' _ "$tmp/$1")"
  [ "$got" = "$3" ] || { echo "agent-env_test: $1: got '$got', want '$3'" >&2; exit 1; }
}
expect repo "" "||"
expect repo "" "orchestrator|orchestrator|" 1
expect repo bob "bob|bob|" 1
expect repo/.claude/worktrees/agent-a1b2 "" "agent-a1b2|agent-a1b2|a1b2"
expect repo/.claude/worktrees/agent-a1b2 bob "bob|bob|a1b2"
expect repo/.claude/worktrees/feature-auth "" "feature-auth|feature-auth|" 1

# mise loads the main checkout's mise.toml, then the worktree's: both files run.
mkdir -p "$tmp/repo/scripts" "$tmp/repo/.claude/worktrees/agent-c3d4/scripts"
cp -f "$here/agent-env.sh" "$tmp/repo/.claude/worktrees/agent-c3d4/scripts/"
# shellcheck disable=SC2016 # expanded by the inner shell
got="$(env -u PACT_AGENT -u BEADS_ACTOR -u PACT_HARNESS_SUBAGENT CLAUDECODE=1 bash -euc \
  '. "$1/scripts/agent-env.sh"; . "$1/.claude/worktrees/agent-c3d4/scripts/agent-env.sh"
   echo "$PACT_AGENT|$BEADS_ACTOR|$PACT_HARNESS_SUBAGENT"' _ "$tmp/repo")"
[ "$got" = "agent-c3d4|agent-c3d4|c3d4" ] || { echo "agent-env_test: both files: got '$got'" >&2; exit 1; }
echo "agent-env_test: ok"
