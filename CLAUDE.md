# Project Instructions for AI Agents

This file provides instructions and context for AI coding agents working on this project.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:cdcea925 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for durable project facts — not per-tool memory files, which fragment across accounts; keep per-operator preferences in your harness's own memory

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->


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
