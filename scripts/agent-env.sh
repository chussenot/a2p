#!/usr/bin/env bash
# Who is acting, for pact, beads and recount. Sourced by mise (`_.source` in
# mise.toml), so every tool run through mise's shims gets it, in any worktree.
#
# Claude Code runs an isolated subagent in .claude/worktrees/agent-<id>, and <id> also
# names its transcript. Without it pact records only the session, and recount then
# credits the orchestrator with what the worker did. Outside a worktree, nothing is set:
# pact never guesses who the main checkout is. A name already given wins.
_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
case "$_root" in
  */.claude/worktrees/*)
    _name="${_root##*/}"
    export PACT_AGENT="${PACT_AGENT:-$_name}"
    export BEADS_ACTOR="${BEADS_ACTOR:-$PACT_AGENT}"
    if [[ "$_name" =~ ^agent-([0-9a-f]+)$ ]]; then
      export PACT_HARNESS_SUBAGENT="${BASH_REMATCH[1]}"
    fi
    ;;
esac
unset _root _name
