#!/usr/bin/env python3
"""Add this session's recount figures to the agent diagnosis history.

    scripts/agent_report.py HISTORY DIAGNOSIS

HISTORY is the published page's data.json, updated in place (created if it does
not exist): one record per session, replaced when a session is diagnosed again.
DIAGNOSIS is a JSON file:
{"headline": str, "actions": [{"key", "problem", "fix", "bead"}]}, where `key` names
the problem and stays the same from one session to the next.

Then it prints what the self-improve skill has to do, decided by counting:

    improve: KEY    a problem seen in 2 sessions or more that nothing addresses
    evaluate: KEY   an improvement 3 sessions or more have run with, and how often
                    its problem came up without it and with it

Only counts, durations and recount's one-line summaries are kept, never its
evidence, which quotes commands and paths from the transcripts.
Used by the agent-diagnosis skill (.claude/skills/agent-diagnosis/SKILL.md).
"""

from __future__ import annotations

import json
import os
import subprocess
import sys


IMPROVEMENTS = ".claude/improvements.json"
RECURS = 2  # sessions with a problem before it is worth a change
ENOUGH = 3  # sessions with an improvement before it is judged


def improvements_on_main() -> list[dict]:
    """The improvements sessions really run with: a branch's own are not live yet."""
    out = subprocess.run(["git", "show", f"origin/main:{IMPROVEMENTS}"], capture_output=True, text=True)
    return json.loads(out.stdout) if out.returncode == 0 else []


def main_checkout() -> str:
    """Where the live pact ledger is: a worktree holds only an old copy from git."""
    out = subprocess.run(["git", "worktree", "list", "--porcelain"], check=True, capture_output=True, text=True)
    return out.stdout.splitlines()[0].removeprefix("worktree ")


def misattributed(events: list[dict]) -> int:
    """Subagents' pact events that do not name their transcript.

    recount credits those to the orchestrator, with certainty (scripts/agent-env.sh).
    """
    return sum(
        1 for e in events if (e.get("worktree") or "").startswith("agent-") and not e.get("harness_subagent")
    )


def machine(start: str, end: str) -> dict | None:
    """Disk, memory, CPU and I/O of this machine during the session (scripts/resources.py)."""
    here = os.path.dirname(os.path.abspath(__file__))
    out = subprocess.run(
        [os.path.join(here, "resources.py"), "summary", "--since", start, "--until", end],
        capture_output=True, text=True,
    )  # fmt: skip
    return json.loads(out.stdout) if out.returncode == 0 and out.stdout.strip() else None


def recount(*args: str) -> dict:
    # The JSON goes to stdout and the human digest to stderr.
    out = subprocess.run(
        ["recount", *args, "--repo", main_checkout(), "--json"],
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


def record(
    friction: dict, session_id: str, start: str, end: str, diagnosis: dict, live: list[dict],
    machine: dict | None = None,
) -> dict:  # fmt: skip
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
        "improvements": [{"key": i["key"], "change": i["change"]} for i in live],
        "machine": machine,
        "diagnosis": {
            "headline": diagnosis["headline"],
            "actions": [
                {"key": a["key"], "problem": a["problem"], "fix": a["fix"], "bead": a.get("bead", "")}
                for a in diagnosis["actions"]
            ],
        },
    }


def merge(history: list[dict], new: dict) -> list[dict]:
    """History with `new` in place of the same session's record, oldest first."""
    kept = [r for r in history if r["session"] != new["session"]]
    return sorted([*kept, new], key=lambda r: r["start"])


def todo(history: list[dict], ledger: list[dict]) -> list[str]:
    """What the counts call for. `ledger` is the checkout's improvements file."""
    seen: dict[str, int] = {}
    for r in history:
        for key in {a["key"] for a in r["diagnosis"]["actions"]}:
            seen[key] = seen.get(key, 0) + 1
    addressed = {i["key"] for i in ledger}
    lines = [
        f"improve: {key} (in {n} of {len(history)} sessions)"
        for key, n in sorted(seen.items(), key=lambda kv: (-kv[1], kv[0]))
        if n >= RECURS and key not in addressed
    ]
    for i in ledger:
        if i["verdict"]:
            continue
        hits = {False: 0, True: 0}
        total = {False: 0, True: 0}
        for r in history:
            live = any(x["key"] == i["key"] for x in r["improvements"])
            total[live] += 1
            hits[live] += any(a["key"] == i["key"] for a in r["diagnosis"]["actions"])
        if total[True] >= ENOUGH:
            lines.append(
                f"evaluate: {i['key']} (without it: {hits[False]} of {total[False]} sessions,"
                f" with it: {hits[True]} of {total[True]})"
            )
    return lines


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
    new = record(recount("friction", "--since", start), session_id, start, end, diagnosis, improvements_on_main(), machine(start, end))
    history = merge(history, new)
    with open(history_path, "w", encoding="utf-8") as f:
        f.write("[\n" + ",\n".join(json.dumps(r, ensure_ascii=False) for r in history) + "\n]\n")
    print(f"{history_path}: {len(history)} session(s); this one: {new['calls']} calls, {new['failed']} failed")
    m = new["machine"]
    if m:
        print(
            f"machine: memory peak {m['mem_peak'] / 2**30:.1f} of {m['mem_total'] / 2**30:.1f} GB,"
            f" disk left at worst {m['disk_min_avail'] / 2**30:.1f} GB,"
            f" {m['cpu_over_secs'] // 60} min with more than twice as many tasks as cores,"
            f" work waited for the disk {m['io_wait'] * 100:.0f}% of the time"
        )
    with open(os.path.join(main_checkout(), ".pact/events.jsonl"), encoding="utf-8") as f:
        wrong = misattributed([json.loads(line) for line in f if line.strip()])
    if wrong:
        print(f"warning: {wrong} pact event(s) of subagents would be credited to the orchestrator: do not trust")
        print("         recount's transcript for them, and see scripts/agent-env.sh")
    ledger = []
    if os.path.exists(IMPROVEMENTS):
        with open(IMPROVEMENTS, encoding="utf-8") as f:
            ledger = json.load(f)
    for line in todo(history, ledger) or ["nothing to improve or evaluate yet"]:
        print(line)


if __name__ == "__main__":
    main()
