#!/usr/bin/env bash
# Self-test of scripts/resources.py: the figures of a session, and the guard's rules.
set -euo pipefail
[ "$(uname -s)" = Linux ] || { echo "skip resources_test.sh: it reads /proc"; exit 0; }
cd "$(dirname "$0")"
A2P_RESOURCES_DIR="$(mktemp -d)"
export A2P_RESOURCES_DIR
trap 'rm -rf "$A2P_RESOURCES_DIR"' EXIT

python3 - <<'PY'
import importlib.util, io, json, os, sys
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("resources", "resources.py")
r = importlib.util.module_from_spec(spec); spec.loader.exec_module(r)

G = 2**30
def s(t, disk, mem, tasks):
    return {"t": t, "secs": 10, "disk_avail": disk * G, "mem_total": 16 * G, "mem_avail": (16 - mem) * G, "cpu_busy": 0.5,
            "cpu_tasks": tasks, "mem_wait": 0, "io_wait": 0.1, "read": 1, "written": 2, "worktrees": tasks}
with open(r.SAMPLES, "w") as f:
    f.write("\n".join(json.dumps(x) for x in [s(10, 50, 2, 1), s(20, 44, 9, 12), s(30, 46, 3, 2)]) + "\n{cut\n")
assert r.summary(r.load(40)) is None, "no samples is not a session without load"
m = r.summary(r.load())
assert (m["samples"], m["mem_peak"], m["disk_min_avail"], m["disk_written_net"]) == (3, 9 * G, 44 * G, 4 * G), m
assert (m["cpu_tasks_peak"], m["worktrees_peak"], m["written"]) == (12, 12, 6), m
assert m["cpu_over_secs"] == (10 if 12 > r.OVER * os.cpu_count() else 0), m
assert r.summary(r.load(15, 25))["samples"] == 1

# One sample of the real machine has every key the summary reads.
before = r.counters()
real = r.sample(before, r.counters(), 0.0)
assert set(real) == set(s(0, 0, 0, 0)), set(real) ^ set(s(0, 0, 0, 0))
assert real["disk_avail"] > 0 and real["mem_total"] > real["mem_avail"] > 0

def guard(disk, mem, active=False):
    r.disk_avail, r.memory = (lambda: disk * G), (lambda: (16 * G, mem * G))
    sys.stdin, out = io.StringIO(json.dumps({"session_id": "s1", "stop_hook_active": active})), io.StringIO()
    sys.stdout, old = out, sys.stdout
    try:
        r.guard()
    finally:
        sys.stdout = old
    return out.getvalue()
assert guard(50, 10) == "", "nothing is low"
assert guard(2, 10, active=True) == "", "never while a stop hook is already answered"
asked = guard(2, 10)
assert json.loads(asked)["decision"] == "block" and "low on disk:" in asked, asked
assert guard(2, 10) == "", "asked once"
assert guard(50, 10) == "" and '"block"' in guard(2, 10), "asked again after it recovered"
assert "low on memory:" in guard(2, 1), "memory is asked for on its own, disk was already asked"
PY
echo "resources_test: ok"
