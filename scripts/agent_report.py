#!/usr/bin/env python3
"""Add this session's recount figures to the agent diagnosis history.

    scripts/agent_report.py HISTORY DIAGNOSIS

HISTORY is the published page's data.json, updated in place (created if it does
not exist): one record per session, replaced when a session is diagnosed again.
DIAGNOSIS is a JSON file: {"headline": str, "actions": [{"problem", "fix", "bead"}]}.

Only counts, durations and recount's one-line summaries are kept, never its
evidence, which quotes commands and paths from the transcripts.
Used by the agent-diagnosis skill (.claude/skills/agent-diagnosis/SKILL.md).
"""

from __future__ import annotations

import json
import os
import subprocess
import sys


def recount(*args: str) -> dict:
    # The JSON goes to stdout and the human digest to stderr.
    out = subprocess.run(
        ["recount", *args, "--repo", ".", "--json"],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    return json.loads(out.stdout)


def session_window(sessions: dict, session_id: str) -> tuple[str, str]:
    """First and last timestamp of the session's own transcript."""
    for s in sessions["sessions"]:
        if os.path.basename(s["path"]) == f"{session_id}.jsonl":
            return s["first_ts"], s["last_ts"]
    raise SystemExit(f"agent_report: no transcript for session {session_id} on this machine")


def record(friction: dict, session_id: str, start: str, end: str, diagnosis: dict) -> dict:
    agents = friction["agents"]

    def total(key: str) -> int:
        return sum(a[key] or 0 for a in agents)

    return {
        "session": session_id,
        "start": start,
        "end": end,
        "agents": len(agents),
        "calls": total("tool_calls"),
        "failed": total("failed_tool_calls"),
        "compactions": total("compactions"),
        "tool_secs": total("tool_secs"),
        "blocked_secs": total("lease_blocked_secs"),
        "refusals": total("refusals"),
        "models": {
            name: {
                "requests": m["requests"],
                "output": m["output"],
                "fresh_input": m["input"] + m["cache_creation"],
                "cached_input": m["cache_read"],
            }
            for name, m in friction["tokens"]["by_model"].items()
        },
        "findings": [
            {k: f[k] for k in ("kind", "category", "count", "confidence", "summary")}
            for f in friction["findings"]
            # recount runs inside a call that has not returned yet: this script's own.
            if (f["kind"], f["count"]) != ("call-without-result", 1)
        ],
        "diagnosis": {
            "headline": diagnosis["headline"],
            "actions": [
                {"problem": a["problem"], "fix": a["fix"], "bead": a.get("bead", "")}
                for a in diagnosis["actions"]
            ],
        },
    }


def merge(history: list[dict], new: dict) -> list[dict]:
    """History with `new` in place of the same session's record, oldest first."""
    kept = [r for r in history if r["session"] != new["session"]]
    return sorted([*kept, new], key=lambda r: r["start"])


def main() -> None:
    if len(sys.argv) != 3:
        raise SystemExit("usage: agent_report.py HISTORY DIAGNOSIS")
    history_path, diagnosis_path = sys.argv[1:]
    session_id = os.environ.get("CLAUDE_CODE_SESSION_ID")
    if not session_id:
        raise SystemExit("agent_report: CLAUDE_CODE_SESSION_ID is not set; run it from a Claude Code session")
    with open(diagnosis_path, encoding="utf-8") as f:
        diagnosis = json.load(f)
    history = []
    if os.path.exists(history_path):
        with open(history_path, encoding="utf-8") as f:
            history = json.load(f)
    start, end = session_window(recount("sessions"), session_id)
    new = record(recount("friction", "--since", start), session_id, start, end, diagnosis)
    history = merge(history, new)
    with open(history_path, "w", encoding="utf-8") as f:
        f.write("[\n" + ",\n".join(json.dumps(r, ensure_ascii=False) for r in history) + "\n]\n")
    print(f"{history_path}: {len(history)} session(s); this one: {new['calls']} calls, {new['failed']} failed")


if __name__ == "__main__":
    main()
