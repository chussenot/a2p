---
title: Watch and free the machine's resources
description: Read the disk allowance, memory, CPU and I/O of a Claude Code cloud machine, free disk safely, and size a multi-agent run to what the machine has.
audience: contributors
---

# Watch and free the machine's resources

Every agent, build and container of a cloud session shares one machine. Its figures
are in [Session machine](../reference/harness.md#session-machine).

## 1. See what is used

```bash
mise run resources
```

```text
Disk    53.8 GB left to write (the session's allowance: df's Avail, not Size - Used)
          2.6 GB  Docker images, containers and volumes  scripts/kind.sh down; docker system prune
          1.5 GB  temporary files                        delete what you created there
          0.8 GB  pinned tools                           needed
          0.6 GB  other caches (mise, uv, linters)       uv cache clean; mise cache clear
          0.4 GB  Go build cache                         mise run trim -- --apply
Memory  1.2 GB of 15.7 GB in use. No swap: at 0 left, the kernel kills a process
CPU     4 cores, load 0.74
Last 5 minutes: CPU 17% busy, 2.0 tasks wanted a core on average (peak 7.8), 0 s with more than 2 per core; work waited for the disk 0% of the time (peak 1%); 0.2 GB written, 0.4 GB read
Docker  Images: 3, 1.458GB (115.2MB (7%) reclaimable); Containers: 1, 3.916MB (0B (0%) reclaimable); Local Volumes: 1, 1.294GB (0B (0%) reclaimable); Build Cache: 0, 0B (0B reclaimable)
```

The last column of each disk line is how to free it. `Last 5 minutes` comes from the sampler the session hook
starts. On your own Linux machine, start it with `scripts/resources.py sample &`; on
another system the command prints nothing.

## 2. Free disk

In this order, stopping when there is enough:

1. `mise run trim` prints what it would remove; `mise run trim -- --apply` removes it:
   old Go build cache entries, the packages of `backstage/` when nobody used them for two
   hours, and finished git worktrees
   ([exact rules](../reference/harness.md#session-machine)). It is safe while builds
   run.
2. `scripts/kind.sh down` if the cluster is not needed: 1.2 GB of disk and 0.6 GB of
   memory for the cluster alone,
   [several times that](../reference/harness.md#session-machine) with Argo CD,
   Crossplane and GitLab. It deletes the data of GitLab and of a2p: run
   [`scripts/platform.sh down`](run-platform.md#remove) first, which saves them.
3. `docker system prune` removes stopped containers and untagged images; with
   `--all`, every image no container uses. Add `--volumes` only for data you created.
4. Delete what you built: `dist/`, `site/`, your files in the scratch directory.

Never run `go clean -cache` while anything builds, and never delete data you did not
create without asking.

If that is not enough, commit and push, then start a new session: its machine is
fresh.

## 3. Size a multi-agent run

- **Give parallel agents work that is mostly reading and editing.** Builds are no
  faster in parallel
  ([why](../explanation/agent-workflow.md#why-the-machine-is-measured)).
- **Run `mise run check` in one agent at a time when you can**: at a landing, not
  after every edit.
- **Run Go through mise** (`mise run ...`, `mise exec -- go ...`, or plain `go` where mise's
  shims are on `PATH`, as in a cloud session), so that worktrees share build cache
  entries.
- **Start the cluster once**, from the main checkout, before the agents need it. It
  costs [little at rest](../reference/harness.md#session-machine) without GitLab, and
  nothing is gained by one per agent.
- **Give every container a memory limit**
  ([Run a container](run-containers.md#run-a-container)).

## 4. When Claude is asked to free resources

A [`Stop` hook](../reference/harness.md#claude-code-hooks) asks when little disk or
memory is left. Follow [section 2](#2-free-disk); for memory, stop a container, the
cluster, [the platform in it](run-platform.md#remove) or a parallel build. Then tell the user what was freed and what is left.

## 5. Read a session afterwards

```bash
scripts/resources.py summary --since 2026-12-24T12:00:00Z   # JSON, sizes in bytes
```

The [agent diagnosis](track-work.md#7-diagnose-how-the-agents-work) stores the same
summary with each session and shows it on its page, so sessions can be compared.
