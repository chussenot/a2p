#!/usr/bin/env python3
"""Track the machine a session runs on: disk allowance, memory, CPU and I/O.

    scripts/resources.py            what is used now, and what uses the disk
    scripts/resources.py sample     record one sample every 10 seconds, until killed
    scripts/resources.py summary [--since RFC3339] [--until RFC3339]
                                    figures over the recorded samples, as JSON
    scripts/resources.py guard      Stop hook: ask Claude to free disk or memory when low

A cloud session has a fixed disk allowance, no swap and four cores, shared by every
agent, build and container of the session. The sampler is started by the session hook
and costs a few file reads per sample. Samples stay on the machine, in
$A2P_RESOURCES_DIR (default /tmp/a2p-resources-<uid>). Linux only: it reads /proc.
"""

from __future__ import annotations

import argparse
import datetime
import fcntl
import json
import os
import shutil
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DIR = os.environ.get("A2P_RESOURCES_DIR") or f"/tmp/a2p-resources-{os.getuid()}"
SAMPLES = os.path.join(DIR, "samples.jsonl")
INTERVAL = 10
GB = 2**30
# Below these, the guard asks for space or memory to be freed. A Go build of a large
# program can write several GB, and without swap the kernel kills a process at 0.
LOW_DISK = 8 * GB
LOW_MEMORY = 1.5 * GB
# Tasks wanting a core, per core, above which work is counted as slowed by other work.
# One cold Go build alone reaches about 2: it starts as many compilers as cores.
OVER = 2


def read(path: str) -> str:
    with open(path, encoding="utf-8") as f:
        return f.read()


def disk_avail() -> int:
    """What the session may still write: the allowance, which is `Avail` and not `Size - Used`."""
    s = os.statvfs(ROOT)
    return s.f_bavail * s.f_frsize


def memory() -> tuple[int, int]:
    info = {line.split(":")[0]: int(line.split()[1]) * 1024 for line in read("/proc/meminfo").splitlines()}
    return info["MemTotal"], info["MemAvailable"]


def cpu_ticks() -> tuple[int, int, int]:
    """Total, idle and iowait ticks of all cores since boot."""
    v = [int(x) for x in read("/proc/stat").splitlines()[0].split()[1:9]]
    return sum(v), v[3], v[4]


def runnable() -> int:
    """Tasks running or waiting for a core right now, this one excluded."""
    for line in read("/proc/stat").splitlines():
        if line.startswith("procs_running"):
            return int(line.split()[1]) - 1
    return 0


def stalled(resource: str) -> int:
    """Microseconds, since boot, during which at least one task waited for `resource`."""
    try:
        return int(read(f"/proc/pressure/{resource}").splitlines()[0].rsplit("=", 1)[1])
    except OSError:
        return 0


def disk_io() -> tuple[int, int]:
    """Bytes read and written since boot on the device that holds the repository."""
    dev = os.stat(ROOT).st_dev
    for line in read("/proc/diskstats").splitlines():
        f = line.split()
        if (int(f[0]), int(f[1])) == (os.major(dev), os.minor(dev)):
            return int(f[5]) * 512, int(f[9]) * 512
    return 0, 0


def worktrees() -> int:
    try:
        return len(os.listdir(os.path.join(ROOT, ".claude", "worktrees")))
    except OSError:
        return 0


def counters() -> dict:
    total, idle, iowait = cpu_ticks()
    rd, wr = disk_io()
    return {
        "t": time.time(), "total": total, "idle": idle, "iowait": iowait, "read": rd, "written": wr,
        "memory": stalled("memory"), "io": stalled("io"),
    }  # fmt: skip


def sample(before: dict, now: dict, tasks: float) -> dict:
    """One line of the samples file: levels now, and rates since `before`.

    `tasks` is the average number of tasks that wanted a core. A Go build alone asks
    for every core, so "some task waited" says nothing: the count says how many times
    over the cores are asked for.
    """
    ticks = max(now["total"] - before["total"], 1)
    micros = max((now["t"] - before["t"]) * 1e6, 1)
    mem_total, mem_avail = memory()
    return {
        "t": int(now["t"]),
        "secs": round(now["t"] - before["t"]),
        "disk_avail": disk_avail(),
        "mem_total": mem_total,
        "mem_avail": mem_avail,
        "cpu_busy": round(1 - (now["idle"] - before["idle"] + now["iowait"] - before["iowait"]) / ticks, 3),
        "cpu_tasks": round(tasks, 2),
        "mem_wait": round(min((now["memory"] - before["memory"]) / micros, 1), 3),
        "io_wait": round(min((now["io"] - before["io"]) / micros, 1), 3),
        "read": now["read"] - before["read"],
        "written": now["written"] - before["written"],
        "worktrees": worktrees(),
    }


def run_sampler(interval: int) -> None:
    os.makedirs(DIR, exist_ok=True)
    lock = open(os.path.join(DIR, "sampler.lock"), "w")  # noqa: SIM115 - held for the process's life
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        return  # one sampler a machine: another one is running
    before = counters()
    while True:
        tasks = 0
        for _ in range(interval):
            time.sleep(1)
            tasks += runnable()
        now = counters()
        with open(SAMPLES, "a", encoding="utf-8") as f:
            f.write(json.dumps(sample(before, now, tasks / interval)) + "\n")
        before = now


def load(since: float = 0, until: float = float("inf")) -> list[dict]:
    try:
        lines = read(SAMPLES).splitlines()
    except OSError:
        return []
    out = []
    for line in lines:
        try:
            s = json.loads(line)
        except ValueError:
            continue  # a line cut by a restart of the machine
        if since <= s["t"] <= until:
            out.append(s)
    return out


def summary(samples: list[dict]) -> dict | None:
    """The figures the agent diagnosis keeps for a session. None without samples."""
    if not samples:
        return None

    def mean(key: str) -> float:
        return round(sum(s[key] for s in samples) / len(samples), 3)

    return {
        "samples": len(samples),
        "mem_total": samples[-1]["mem_total"],
        "mem_peak": max(s["mem_total"] - s["mem_avail"] for s in samples),
        "disk_min_avail": min(s["disk_avail"] for s in samples),
        "disk_written_net": samples[0]["disk_avail"] - samples[-1]["disk_avail"],
        "cpu_busy": mean("cpu_busy"),
        "cpu_busy_peak": max(s["cpu_busy"] for s in samples),
        "cores": os.cpu_count(),
        "cpu_tasks": mean("cpu_tasks"),
        "cpu_tasks_peak": max(s["cpu_tasks"] for s in samples),
        "cpu_over_secs": sum(s["secs"] for s in samples if s["cpu_tasks"] > OVER * (os.cpu_count() or 1)),
        "mem_wait_peak": max(s["mem_wait"] for s in samples),
        "io_wait": mean("io_wait"),
        "io_wait_peak": max(s["io_wait"] for s in samples),
        "read": sum(s["read"] for s in samples),
        "written": sum(s["written"] for s in samples),
        "worktrees_peak": max(s["worktrees"] for s in samples),
    }


def du(path: str) -> int | None:
    try:
        # The packages of backstage/ in a worktree are links to those that are counted by themselves.
        out = subprocess.run(["du", "-sxk", "--exclude=backstage/node_modules", path], capture_output=True, text=True, timeout=30)
        return int(out.stdout.split()[0]) * 1024
    except (OSError, ValueError, IndexError, subprocess.TimeoutExpired):
        return None


def go_env(name: str, default: str) -> str:
    try:
        out = subprocess.run(["go", "env", name], capture_output=True, text=True, timeout=10, cwd=ROOT)
        return out.stdout.strip() or default
    except (OSError, subprocess.TimeoutExpired):
        return default


def consumers() -> list[tuple[int, str, str]]:
    """What uses the disk, largest first: (bytes, what, how to free it)."""
    home = os.path.expanduser("~")
    places = [
        (go_env("GOCACHE", f"{home}/.cache/go-build"), "Go build cache", "mise run trim -- --apply"),
        (go_env("GOMODCACHE", f"{home}/go/pkg/mod"), "Go module cache", "go clean -modcache, when nothing builds"),
        ("/var/lib/docker", "Docker images, containers and volumes", "scripts/kind.sh down; docker system prune"),
        (f"{home}/.local/share/mise", "pinned tools", "needed"),
        (f"{os.environ.get('XDG_CACHE_HOME') or home + '/.cache'}/a2p/yarn", "packages of backstage/", "mise run trim -- --apply"),
        (f"{home}/.cache", "other caches (mise, uv, linters)", "uv cache clean; mise cache clear"),
        (os.path.join(ROOT, ".claude", "worktrees"), "agents' worktrees", "mise run trim -- --apply"),
        (os.path.join(ROOT, "dist"), "built binaries", "rm -rf dist"),
        (os.path.join(ROOT, "site"), "built documentation", "rm -rf site"),
        ("/tmp", "temporary files", "delete what you created there"),
    ]
    places = [p for p in places if os.path.exists(p[0])]
    with ThreadPoolExecutor(len(places)) as pool:
        sizes = list(pool.map(du, [p[0] for p in places]))
    # The Go build cache and the packages of backstage/ are inside ~/.cache: count them once.
    by_path = {p[0]: s for p, s in zip(places, sizes) if s}
    cache = f"{home}/.cache"
    if cache in by_path:
        by_path[cache] -= sum(s for p, s in by_path.items() if p != cache and p.startswith(cache + "/"))
    return sorted(((s, p[1], p[2]) for p in places if (s := by_path.get(p[0]))), reverse=True)


def gb(n: float) -> str:
    return f"{n / GB:.1f} GB"


def pct(x: float) -> str:
    return f"{x * 100:.0f}%"


def snapshot() -> None:
    mem_total, mem_avail = memory()
    avail = disk_avail()
    print(f"Disk    {gb(avail)} left to write (the session's allowance: df's Avail, not Size - Used)")
    for size, what, how in consumers():
        if size >= 50 * 2**20:
            print(f"        {gb(size):>8}  {what:<38} {how}")
    print(f"Memory  {gb(mem_total - mem_avail)} of {gb(mem_total)} in use. No swap: at 0 left, the kernel kills a process")
    load1 = read("/proc/loadavg").split()[0]
    print(f"CPU     {os.cpu_count()} cores, load {load1}")
    recent = summary(load(since=time.time() - 300))
    if recent:
        print(
            f"Last 5 minutes: CPU {pct(recent['cpu_busy'])} busy,"
            f" {recent['cpu_tasks']:.1f} tasks wanted a core on average (peak {recent['cpu_tasks_peak']:.1f}),"
            f" {recent['cpu_over_secs']} s with more than {OVER} per core;"
            f" work waited for the disk {pct(recent['io_wait'])} of the time (peak {pct(recent['io_wait_peak'])});"
            f" {gb(recent['written'])} written, {gb(recent['read'])} read"
        )
    else:
        print("No samples in the last 5 minutes: start `scripts/resources.py sample` in the background")
    if shutil.which("docker"):
        fmt = "{{.Type}}: {{.TotalCount}}, {{.Size}} ({{.Reclaimable}} reclaimable)"
        try:
            out = subprocess.run(["docker", "system", "df", "--format", fmt], capture_output=True, text=True, timeout=30)
            lines = out.stdout.strip().splitlines() if out.returncode == 0 else []
        except subprocess.TimeoutExpired:
            lines = []
        print("Docker  " + ("; ".join(lines) if lines else "the daemon does not answer"))
    if avail < LOW_DISK:
        print(f"LOW DISK: under {gb(LOW_DISK)}. Free the largest items above that are not needed.")
    if mem_avail < LOW_MEMORY:
        print(f"LOW MEMORY: under {gb(LOW_MEMORY)}. Stop a container, a cluster or a parallel build.")


def guard() -> None:
    """Stop hook. Asks once per session and per resource, again only after it recovered."""
    try:
        hook = json.load(sys.stdin)
    except ValueError:
        hook = {}
    session = hook.get("session_id") or "unknown"
    if hook.get("stop_hook_active"):
        return
    _, mem_avail = memory()
    low = {
        "disk": disk_avail() < LOW_DISK,
        "memory": mem_avail < LOW_MEMORY,
    }
    os.makedirs(DIR, exist_ok=True)
    asked = []
    for what, is_low in low.items():
        mark = os.path.join(DIR, f"asked-{what}-{os.path.basename(session)}")
        if not is_low:
            if os.path.exists(mark):
                os.remove(mark)
        elif not os.path.exists(mark):
            open(mark, "w").close()
            asked.append(what)
    if not asked:
        return
    reason = (
        f"This machine is low on {' and '.join(asked)}: {gb(disk_avail())} of disk left to write,"
        f" {gb(mem_avail)} of memory available. A full disk or an exhausted memory stops every agent"
        " of the session. Run `mise run resources`, free what is not needed (it says how; never"
        " `go clean -cache` while something builds, never data you did not create), then tell the"
        " user what you freed and what is left."
    )
    print(json.dumps({"decision": "block", "reason": reason}))


def when(text: str) -> float:
    return datetime.datetime.fromisoformat(text.replace("Z", "+00:00")).timestamp()


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="command")
    sub.add_parser("sample").add_argument("--interval", type=int, default=INTERVAL)
    s = sub.add_parser("summary")
    s.add_argument("--since", type=when, default=0)
    s.add_argument("--until", type=when, default=float("inf"))
    sub.add_parser("guard")
    args = parser.parse_args()
    if sys.platform != "linux":
        if args.command == "summary":
            print("null")
        return
    if args.command == "sample":
        run_sampler(args.interval)
    elif args.command == "summary":
        print(json.dumps(summary(load(args.since, args.until))))
    elif args.command == "guard":
        guard()
    else:
        snapshot()


if __name__ == "__main__":
    main()
