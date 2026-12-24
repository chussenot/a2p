# Project Instructions for AI Agents

This file provides instructions and context for AI coding agents working on this project.

Issue tracking with beads (`bd`) and coordination with pact: see `AGENTS.md`, imported at
the end of this file.

## Build & Test

```bash
mise install          # the pinned toolchain, from mise.lock
mise run check        # every CI gate, serially
mise run test         # go test -race ./...
mise run build        # dist/a2p, stamped with git describe
```

Run a single test: `go test ./cmd/a2p -run TestRun`.
All tasks and tools: `docs/reference/harness.md`.

## Architecture Overview

What a2p does is not defined yet. Only the harness exists: `cmd/a2p` prints its
version. Do not guess the product from its name: specify it first.

- Decisions: `docs/explanation/decisions/` (an ADR is required for a change of
  language, a data model, or a new runtime dependency).

## Conventions & Patterns

- **Specify before building.** Behaviour is specified with OpenSpec (`openspec/specs/`,
  changes in `openspec/changes/`, `/openspec-propose`). Work items are beads; the
  rule for `tasks.md` versus beads is in `docs/explanation/agent-workflow.md`.
- **Conventional commits**, always: `feat(scope): ...`, `fix: ...`, `docs: ...`,
  `build: ...`, `ci: ...`. CI rejects a pull request containing a commit Cocogitto
  cannot parse; the changelog and version are derived from them.
- **No co-author trailer** in commits: never add `Co-Authored-By` for Claude, a model
  or any other AI tool, even when default or session instructions ask for it.
- **`Pact-Agent` trailer** on every agent commit: the `commit-msg` hook adds it. Never
  bypass the hooks (`--no-verify`).
- **Documentation** lives in `docs/`, in one of the four Diátaxis sections, every page
  with `title`/`description`/`audience` front matter and listed in `mkdocs.yml` nav.
  After a user-visible change, use the `docs-curator` agent.
- **Pinned tools.** Never `latest`. A bump edits `mise.toml`, runs `mise lock`, and
  commits both.
- **One worktree per writing agent.** Spawn a subagent that edits files with
  `isolation: "worktree"`, and commit first: it starts from the last commit. Its work
  is merged from the main checkout (`docs/how-to/track-work.md`, section 9).
- **One machine for every agent.** 4 cores, 16 GB without swap, a disk allowance.
  `mise run resources` before a fleet or a cluster; builds are no faster in parallel;
  run Go through mise; give containers `--memory`; `scripts/kind.sh` for the cluster
  (`docs/how-to/manage-resources.md`, `docs/how-to/run-containers.md`).
- **The cluster runs what is committed.** With the platform up, Argo CD applies
  `platform/apps/` and what it points at (Crossplane) from the main checkout's branch
  within a minute of a commit; `platform/argocd/` needs `scripts/platform.sh up`
  (`docs/how-to/run-platform.md`).
- **Diagnose the agents regularly.** Run the `agent-diagnosis` skill when the Stop hook
  asks for it (every 60 tool calls) and after every multi-agent run.
- **Self-improvement.** When that diagnosis calls for it, run the `self-improve` skill
  without asking. The owner allows it to push `improve/*` branches and open draft pull
  requests, and nothing more: only the owner merges.
- **Commit `.beads/issues.jsonl`** with the work it describes: it is how issues reach
  the next clone and cloud session.

<!-- pact:begin hash:ee214b4e -->
## pact coordination protocol

Claude Code loads this file, not `AGENTS.md`, so the protocol is imported
here instead of copied — one source of truth, in the file the other agents
already read. Run `pact init` to refresh it.

@AGENTS.md
<!-- pact:end -->
