#!/usr/bin/env bash
# Stop hook: every 60 tool calls of a session, ask Claude to run the
# agent-diagnosis skill before it stops. Transcripts exist only on the machine
# the session ran on, and a cloud container is discarded, so the diagnosis has
# to happen inside the session. AGENT_DIAGNOSIS=off switches it off.
set -euo pipefail

EVERY=60
[ "${AGENT_DIAGNOSIS:-}" != off ] || exit 0
command -v python3 >/dev/null || exit 0

{ read -r session; read -r transcript; read -r active; } < <(python3 -I -c '
import json, sys
d = json.load(sys.stdin)
print(d.get("session_id", ""), d.get("transcript_path", ""), d.get("stop_hook_active", False), sep="\n")')
if [ "$active" = True ] || [ -z "$session" ] || [ ! -f "$transcript" ]; then exit 0; fi

# The mark holds the call count at the last request. It is written when asking,
# not when the diagnosis is done, so a refused request cannot loop.
dir="${AGENT_DIAGNOSIS_DIR:-${TMPDIR:-/tmp}/agent-diagnosis-$(id -u)}"
mark="$dir/$session"
calls="$({ grep -o '"type":"tool_use"' "$transcript" || true; } | wc -l)"
last="$(cat "$mark" 2>/dev/null || echo 0)"
[ $((calls - last)) -ge "$EVERY" ] || exit 0
mkdir -p "$dir"
echo "$calls" >"$mark"

python3 -I -c '
import json
print(json.dumps({"decision": "block", "reason": "Periodic agent diagnosis is due (.claude/hooks/agent-diagnosis.sh). Run the agent-diagnosis skill now, then stop. Close with one line on the result, and repeat any question the user still has to answer."}))'
