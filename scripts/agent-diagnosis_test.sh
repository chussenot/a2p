#!/usr/bin/env bash
# Self-test of scripts/agent_report.py and .claude/hooks/agent-diagnosis.sh.
set -euo pipefail
cd "$(dirname "$0")/.."
t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
fail() { echo "agent-diagnosis_test: $*" >&2; exit 1; }

PYTHONDONTWRITEBYTECODE=1 PYTHONPATH=scripts python3 - <<'PY'
from agent_report import merge, misattributed, record, todo
agent = {"tool_calls": 9, "failed_tool_calls": 1, "compactions": 0, "tool_secs": 5, "lease_blocked_secs": 0, "refusals": None}
finding = {"kind": "tool-failures", "category": "tool", "count": 1, "confidence": "CONFIRMED", "summary": "s", "evidence": ["SECRET"]}
friction = {
    "agents": [agent, agent],
    "tokens": {"by_model": {"m": {"requests": 1, "input": 2, "output": 3, "cache_read": 4, "cache_creation": 5}}},
    "findings": [finding, {**finding, "kind": "call-without-result"}],
}
r = record(friction, "b", "2026-01-02", "2026-01-03", {"headline": "h", "actions": [{"key": "k", "problem": "p", "fix": "f"}]}, [])
assert (r["calls"], r["failed"], r["refusals"]) == (18, 2, 0), r
assert r["models"]["m"]["fresh_input"] == 7, r
assert [f["kind"] for f in r["findings"]] == ["tool-failures"], r
assert "SECRET" not in str(r), "evidence must not be published"
history = merge([{"session": "b", "start": "2026-01-02"}, {"session": "c", "start": "2026-01-01"}], r)
assert [x["session"] for x in history] == ["c", "b"] and history[1] is r, history

assert misattributed([
    {"worktree": "main"}, {"worktree": "agent-a1", "harness_subagent": "a1"}, {"worktree": "agent-a1"},
]) == 1

def session(keys, live):
    return {"diagnosis": {"actions": [{"key": k} for k in keys]}, "improvements": [{"key": k} for k in live]}
entry = {"key": "a", "verdict": ""}
assert todo([session(["a"], [])], []) == [], "one session is not a pattern"
assert todo([session(["a", "a"], [])] * 2, []) == ["improve: a (in 2 of 2 sessions)"]
assert todo([session(["a"], [])] * 2, [entry]) == [], "already addressed"
past = [session(["a"], [])] * 2 + [session([], ["a"])] * 2
assert todo(past, [entry]) == [], "judged too early"
past.append(session(["a"], ["a"]))
assert todo(past, [entry]) == ["evaluate: a (without it: 2 of 2 sessions, with it: 1 of 3)"]
assert todo(past, [{"key": "a", "verdict": "kept: x"}]) == [], "judged twice"

import json
entries = json.load(open(".claude/improvements.json"))
for e in entries:
    assert set(e) == {"key", "problem", "change", "verdict"}, f"bad entry: {e}"
assert len({e["key"] for e in entries}) == len(entries), "duplicate key"
PY

hook() { printf '{"session_id":"s","transcript_path":"%s","stop_hook_active":%s}' "$t/log" "$1" | AGENT_DIAGNOSIS_DIR="$t/marks" .claude/hooks/agent-diagnosis.sh; }
calls() { for _ in $(seq "$1"); do echo '{"type":"tool_use"}'; done >>"$t/log"; }
calls 59
[ -z "$(hook false)" ] || fail "asked before 60 calls"
calls 1
[ -z "$(hook true)" ] || fail "asked while already continuing from a stop hook"
[[ "$(hook false)" == *'"decision": "block"'* ]] || fail "did not ask at 60 calls"
[ -z "$(hook false)" ] || fail "asked twice for the same calls"
calls 60
[[ "$(hook false)" == *'"decision": "block"'* ]] || fail "did not ask again 60 calls later"
[ -z "$(calls 60; AGENT_DIAGNOSIS=off hook false)" ] || fail "asked although switched off"
echo "agent-diagnosis_test: ok"
