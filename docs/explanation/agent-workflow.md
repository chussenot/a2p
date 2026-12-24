---
title: Agent workflow and harness
description: What OpenSpec, beads, pact, recount, Ponytail, Cocogitto and mise are each for, where their responsibilities stop, and why the harness is built the way it is.
audience: contributors
---

# Agent workflow and harness

This project is built by coding agents as much as by people, often several at once
and often in short-lived cloud containers. The harness gives each concern one tool
and one source of truth, so that no two tools disagree about the same fact. The
steps are in [Plan and track work](../how-to/track-work.md); the facts in the
[harness reference](../reference/harness.md).

## One question per tool

| Tool | Answers | Source of truth | Does not |
|---|---|---|---|
| OpenSpec | What must the tool do, and what is changing? | `openspec/specs/`, `openspec/changes/` | track who works on what |
| beads | What work is there, what blocks what, who has it? | `.beads/`, exported to `.beads/issues.jsonl` | describe behaviour |
| pact | Who is touching which files right now, and what did agents ask each other? | `.pact/events.jsonl`, `.pact/messages.jsonl` | track tasks: it reads beads and never writes to it |
| recount | Why did an agent do that? | agent session transcripts, joined to `.pact/events.jsonl` | store anything: no database, no network |
| Ponytail | What is the smallest change that works? | the plugin's instructions, injected into each session | enforce anything: it is guidance |
| Cocogitto | What changed since the last release, and what is the next version? | the conventional commits in git | decide what is worth releasing |
| mise | Which tools, at which versions? | `mise.toml`, `mise.lock` | install anything not in the lockfile |

### OpenSpec's `tasks.md` and beads

They overlap on purpose, and the overlap has a rule. `tasks.md` is part of the
change: it is reviewed with the proposal and says what the change consists of.
beads holds the state of the work: claimed, blocked, done, by whom. Each top-level
task gets one bead, and the bead id is written next to the task.

When they disagree, `tasks.md` is right about scope and beads is right about status.
A task added during implementation is added to both.

## Why issues travel as a committed export

beads stores issues in a local Dolt database. Its own sync pushes that database to
`refs/dolt/data` on the git remote, a ref outside the branches. A cloud session is
set up to push its working branch, and a ref outside the branches neither travels
with a pull request nor gets reviewed in one.

So `.beads/config.yaml` turns on `export.auto` and `export.git-add`: a write
rewrites `.beads/issues.jsonl` and stages it, bd's pre-commit hook does it again
before every commit, and the issues reach `main` in the same pull request as the
work they describe. The session hook rebuilds the
database from that file in every new container (`bd bootstrap`). The cost is that
two branches editing the same issue conflict in the JSONL file like any other file.
The `pact` repository uses the same arrangement.

## Why one lockfile instead of per-environment pins

A Claude Code cloud sandbox answers `api.github.com` for the session's own
repository only, and mise's GitHub backends normally ask that API which file to
download. The `pact` and `recount` repositories work around it with a
`mise.cloud.toml` that repeats every pin as a direct URL and checksum, for the cloud
only.

`mise.lock` does the same job everywhere at once. It records, for each tool and each
platform, the download URL and its sha256, and `locked = true` makes mise install
from it and nothing else, so a locked install never asks the API anything. A cold
install with mise's version mirror turned off was tested to work. There is one pin
per tool, and it is checked on a laptop, in CI and in the cloud alike. It also
locks OpenSpec's npm dependency tree, which a URL pin cannot.

## Why Ponytail is pinned and installed by the hook

`.claude/settings.json` declares the plugin's marketplace and enables the plugin.
That is enough on a laptop, where Claude Code offers to install it. A declaration
fetches nothing, though, and a cloud container starts without the plugin, so the
session hook installs it at user scope, outside the repository.

The marketplace is pinned to a tag. The plugin injects instructions into every
session and reads every prompt, through `SessionStart` and `UserPromptSubmit`
hooks, so a new version should arrive as a commit that can be read and reverted, not on
its own.

## Why commit messages are checked twice

Cocogitto derives the version and the changelog from the commits, and silently
leaves out one it cannot parse. The `commit-msg` hook refuses such a message while
it is still cheap to fix; CI checks the pull request's commits again, for a clone
without the hook.

## Why each session diagnoses itself

recount reads session transcripts, and those exist only on the machine the session
ran on. A cloud container is discarded, so a scheduled job in a new one would find
nothing to read. The Stop hook therefore asks inside the session, every 60 tool
calls: a rule in `CLAUDE.md` alone is easy to forget.

The history is kept in a private Claude artifact and not in git, because this
repository is public. It holds counts, durations, recount's summaries and the
agent's conclusions, never the evidence, which quotes commands.

## Why an agent's worktree carries its identity

A diagnosis is only as good as its attribution. pact records who did what, recount finds
the transcript that explains it, and the link between them is an id. Claude Code gives a
subagent the same environment as its parent, so pact knew the session but not the
subagent. recount then took the session's own transcript, and presented it as certain:
the orchestrator was credited with everything its workers did.

The missing id is in the name of the worktree, `agent-<id>`, so
[`scripts/agent-env.sh`](../../scripts/agent-env.sh) declares it to pact, through mise,
in every command. That is also why agents that write must each have a worktree: a
subagent in the main checkout still cannot be told from the orchestrator. The name is
a convention of Claude Code that could change; `scripts/agent_report.py` warns when a
subagent's events lack the id.

Worktrees start from the current branch (`worktree.baseRef: head`), not from `main`
as Claude Code does by default. Otherwise an agent would build on a tree without the
work it is asked to continue.

## How the project improves itself

A diagnosis nobody acts on changes nothing, and an agent that adds a rule after every
mishap makes the instructions longer and no better. So the loop has three brakes:

- **Counting starts it, not opinion.** `scripts/agent_report.py` asks for a change when
  the same problem was diagnosed in two sessions, and for a verdict when three have run
  with the change.
- **Every change is judged.** Each session's record names the improvements on `main`, so
  the problem's frequency without and with a change can be compared. A change that did
  not help is removed. With so few sessions this is an indication, not proof.
- **The owner decides the merge.** The skill leaves its pull request a draft, which
  GitHub [never merges by itself](#why-a-ready-pull-request-is-merged-without-the-owner),
  because the skill edits the instructions of the agents that follow it.
  Merging without review would let one wrong conclusion, or a sentence planted in
  something an agent read, steer every later session. For the same reason it may not
  touch the gates, permissions, workflows or what judges it.

## Why agents decide, and what waits for the owner

An agent that stops to ask turns every choice into a wait, and most of its questions
have an answer it already holds: it recommends one option and asks for permission to
take it. The owner asked for the opposite. An agent carries out its recommendation
and reports it in one line, and a pull request lists those choices under "Decisions
taken". The review of a decision moves from before the work to after it, where the
owner reads a result instead of a proposal and overturns only what is wrong.

What still waits is what an agent cannot decide, not what it would rather not: the
purpose of the product, legal choices, what only the owner can do or grant, the pull
requests [GitHub does not merge by itself](#why-a-ready-pull-request-is-merged-without-the-owner),
and anything that cannot be undone. Those are beads with the label
`human`, so the owner has one queue (`bd human list`) instead of questions scattered
over sessions, and the agent goes on with everything that does not depend on them.

## Why a ready pull request is merged without the owner

When only the owner merged, every piece of work ended in a wait, and the next one was
stacked on an open pull request. The owner asked for the merge to follow the checks:
[`automerge.yml`](../../.github/workflows/automerge.yml) merges a pull request once it
is not a draft and every workflow of its head commit is green. What was a review
before the merge is now one after it: the pull request lists the decisions taken, and
the undo is a revert.

That makes the checks the only gate, so the rule
([`scripts/automerge.sh`](../../scripts/automerge.sh)) leaves some pull requests to the
owner:

- **A draft is never merged.** An agent marks its pull request ready when the work is
  complete, not when a first push is green. The self-improvement skill never does, and
  the rule refuses its `improve/*` branches anyway:
  [those changes](#how-the-project-improves-itself) stay with the owner.
- **A change to `.github/`, to the rule itself or to `.claude/settings.json` is never
  merged**, a moved or removed file included: they decide which checks run, what holds
  a token that can write, and what an agent may do unasked. The rule does not cover the
  content of the checks: the tasks CI runs are in `mise.toml` and `scripts/`, which most
  work touches, and a change there is merged like any other.
- **The checks ran on the pull request's commit, not on its merge with a newer `main`**:
  the run of `ci` on `main` that follows each merge is what tells.
- **Only the owner's pull requests, from this repository's branches.** The repository
  is public: a fork's pull request, or a bot's, is not merged, however green.
- **The commit that was checked is the commit that is merged**, or nothing is.

GitHub's own auto-merge would only do part of this: it does not look at what a pull
request changes, and it needs [settings](../how-to/configure-github.md) a session cannot
change. A merge
made by a workflow starts no workflow, so this one starts `ci` and `docs` on `main`
itself after merging.

## Why the machine is measured

Agents are added to finish sooner, and the machine decides whether they do. It has
four cores, and one Go build already uses four: three agents that build at once each
wait three times as long, so the run gains nothing from the builds and only from the
reading and editing done in parallel. Memory has no swap behind it and the disk has an
allowance, so a container or a cache that grows stops every agent, not only its owner.

None of this shows in a transcript. An agent sees a slow command, not the two other
builds that slowed it. So a sampler records the machine every 10 seconds, and the
[diagnosis](#why-each-session-diagnoses-itself) stores a summary with each session:
the time spent short of cores, next to the number of worktrees open, says whether the
next run should build in fewer agents at once. The figures are in
[Session machine](../reference/harness.md#session-machine).

Two things are done without asking, because they are safe at any moment: build cache
entries unused for two hours are removed at each session start, and all worktrees
share one copy of each compiled package (without `-trimpath`, the cache key contains the
package's directory, so each worktree would store its own). Everything else that frees space deletes
something somebody may want, so a hook asks Claude to judge it when little is left.

## What leaves the machine

| Source | Sends | Default |
|---|---|---|
| bd | Anonymous usage metrics (command names, bd version, OS) to its maintainers | on; `bd metrics off` turns it off for the machine |
| Ponytail | A per-turn task row to a webhook | off: no webhook is configured; the row is written to a local CSV only |
| pact | OpenTelemetry export | off unless `OTEL_EXPORTER_OTLP_ENDPOINT` is set |
| Agent diagnosis | Session figures and conclusions, to a private Claude artifact | on; `AGENT_DIAGNOSIS=off` turns the hook off |
