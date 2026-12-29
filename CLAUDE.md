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

`a2p serve` lets agents request Capacity: each request becomes a merge request in GitLab,
and the server writes nothing else (ADR-0007). It keeps its agents in PostgreSQL (ADR-0010);
what exists is read from GitLab and Kubernetes, never from there. Behaviour: `openspec/`; API: `docs/reference/capacity-api.md`.

- `internal/capacity`: the model, without input or output or the name of an engine. Kinds, records,
  the phase function.
- `internal/runplane`: the contract of the modules that turn a Capacity into a file and read what
  became of it, one package for each engine; `cmd/a2p/modules.go` names them (ADR-0018).
- `cmd/a2p-terraform`: the program of GitLab's jobs, one Terraform state for each Capacity (ADR-0020).
- `internal/gitlab`, `internal/kube` over `internal/upstream`: all the calls. `TestOnlyWrites`
  fails on a third write.
- `internal/store`: PostgreSQL. Migrations are in `migrations/`; one that was merged never changes.
- `internal/ucp`: discovery and negotiation. `internal/server`: configuration, operations; it
  knows no module.
- Decisions: `docs/explanation/decisions/` (an ADR is required for a change of
  language, a data model, or a new runtime dependency).

## Conventions & Patterns

- **Decide, do not ask.** The owner wants as few decisions as possible. When you have a
  recommendation, carry it out, and say in one line what you chose and why; in a pull
  request, under "Decisions taken", so that it can be overturned. Between options,
  prefer the one that is easy to undo. Ask only for what you cannot decide:
  - what a2p is for, and legal choices such as the licence;
  - what only the owner can do or grant: secrets, paid services, GitHub or Claude
    settings a session is refused, wider access for yourself;
  - merging what GitHub does not merge by itself (below);
  - deleting or overwriting what you did not create, and anything that cannot be undone.

  Such a question never stops the rest: finish what does not depend on it, file it as a
  bead with the label `human` (`bd human list` is the owner's queue), and ask once, with
  your recommendation first.
- **Ready means merged.** Open a pull request as a draft and mark it ready yourself
  when the work is complete: GitHub merges it once its checks are green
  (`.github/workflows/automerge.yml`, the rule in `scripts/automerge.sh`). A draft is
  never merged: that is how to hold one back. Never merge with the API yourself. A pull
  request that changes `.github/`, the rule or `.claude/settings.json` waits for the
  owner: say so, once.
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
- **The cluster runs GitLab's `main`**: GitHub's plus the accepted requests. After a merge on
  GitHub, `git fetch origin && scripts/gitlab.sh push`; to try a commit,
  `GITLAB_MAIN=HEAD scripts/gitlab.sh push`. `platform/argocd/` needs `scripts/platform.sh up`
  (`docs/how-to/run-platform.md`).
- **Diagnose the agents regularly.** Run the `agent-diagnosis` skill when the Stop hook
  asks for it (every 60 tool calls) and after every multi-agent run.
- **Self-improvement.** When that diagnosis calls for it, run the `self-improve` skill
  without asking. The owner allows it to push `improve/*` branches and open draft pull
  requests, which it leaves as drafts: only the owner merges those.
- **Commit `.beads/issues.jsonl`** with the work it describes: it is how issues reach
  the next clone and cloud session.

<!-- pact:begin hash:ee214b4e -->
## pact coordination protocol

Claude Code loads this file, not `AGENTS.md`, so the protocol is imported
here instead of copied — one source of truth, in the file the other agents
already read. Run `pact init` to refresh it.

@AGENTS.md
<!-- pact:end -->
