---
title: Plan and track work
description: Use OpenSpec for what to build, beads for the work items, pact when several agents share the repository, and recount to audit a run.
audience: contributors
---

# Plan and track work

Each tool owns one question; [Agent workflow and harness](../explanation/agent-workflow.md)
explains where each one stops. This page is the sequence for one change.

## 1. Specify the change with OpenSpec

Behaviour is specified before it is built. In Claude Code:

```text
/openspec-propose "<what the change does>"
```

This creates `openspec/changes/<change>/` with a proposal, the spec deltas and a
`tasks.md`. Review and adjust it, then check it:

```bash
openspec validate <change>
```

The accepted behaviour lives in `openspec/specs/`, one capability per directory.

## 2. Turn the tasks into beads

`tasks.md` says what to do; beads tracks who is doing it and what is left. Create
one bead per top-level task, and note the bead id next to the task in `tasks.md`:

```bash
bd create "<task> (openspec: <change>, task 1)" -t task -p 1
bd dep add <later-bead> --blocked-by <earlier-bead>
```

Then work from the queue:

```bash
bd ready                    # unblocked work
bd update <id> --claim      # take it
bd close <id>               # done
```

`bd` re-exports `.beads/issues.jsonl` after a write, at most once a second, and
stages it; bd's pre-commit hook exports it again, so a commit always carries the
current issues (`export.*` in `.beads/config.yaml`). Commit it with your work: it is
how the issues reach a fresh clone and the next cloud session.

## 3. Implement with OpenSpec

```text
/openspec-apply-change <change>
```

Commit as you go, with [conventional commits](../reference/harness.md#commit-types):
`feat(cli): ...`, `fix: ...`. CI rejects a pull request with a commit cog
cannot parse.

## 4. Coordinate several agents with pact

Only needed when more than one agent works in the repository at the same time. Give
each agent an identity, then follow the protocol in `AGENTS.md`:

```bash
export PACT_AGENT=agent-1 BEADS_ACTOR=agent-1
pact msg inbox
pact lease ls
pact lease acquire cmd/a2p/ --note "adding a command"
# ... work ...
pact lease release cmd/a2p/
```

`pact doctor` checks the setup. Commit `.pact/events.jsonl` and
`.pact/messages.jsonl`: they are the run's history.

## 5. Archive the change

When the work is merged:

```text
/openspec-archive-change <change>
```

The spec deltas are merged into `openspec/specs/` and the change moves to
`openspec/changes/archive/`. For a new capability, replace the placeholder under
`## Purpose` in its `spec.md`: `mise run openspec-check` fails until you do.

## 6. Audit a run

To find out why an agent did something:

```bash
pact audit --json | recount testify --repo .        # each finding, with the transcript behind it
recount explain --repo . --event-id <id>            # one event of .pact/events.jsonl
```

`recount doctor` says whether a join can run here at all: it needs the ledger and
the agents' session transcripts on this machine.

## Decisions for the owner

An agent does not ask before it acts on its own recommendation
([why](../explanation/agent-workflow.md#why-agents-decide-and-what-waits-for-the-owner)).
What it cannot decide is a bead with the label `human`:

```bash
bd human list                       # what waits for the owner
bd human respond <id> "the answer"  # answer and close
bd create --title="..." --description="..." --labels human   # an agent files one
```

The choices an agent made are in each pull request, under "Decisions taken". A pull
request that is not a draft is merged by GitHub once its checks are green
([why, and what is never merged that way](../explanation/agent-workflow.md#why-a-ready-pull-request-is-merged-without-the-owner)).
When a ready and green pull request stays open, the rule says why, in the log of the
`automerge` run (the repository's Actions tab) or when asked:

```bash
GITHUB_REPOSITORY=OWNER/REPO AUTOMERGE_DRY_RUN=1 scripts/automerge.sh "$(git rev-parse HEAD)"
```

To undo one, revert its merge commit on a new branch and open a pull request. The
`commit-msg` hook refuses git's default revert message, so write your own:

```bash
git revert --no-commit -m 1 <merge commit>
git restore --source=HEAD --staged --worktree .beads .pact   # keep the issues and logs
git commit -m "revert: <what is undone>"
```

## 7. Diagnose how the agents work

Every 60 tool calls, a Stop hook asks Claude to run the `agent-diagnosis` skill. To
run it yourself, in Claude Code:

```text
/agent-diagnosis
```

It reads `recount friction`, judges the findings, and adds the session to a private
Claude artifact, whose link it gives. `AGENT_DIAGNOSIS=off` in the environment
switches the hook off.

## 8. Review what the project improves by itself

A problem diagnosed in two sessions makes Claude run the `self-improve` skill, which
opens a draft pull request from an `improve/` branch and leaves it a draft: it waits
for you. Review it, then mark it ready; once merged, the change is in force for the
next sessions. After three of them, a second pull
request keeps the change or removes it, on the figures. The changes tried are in
[`.claude/improvements.json`](../../.claude/improvements.json).

## 9. Run agents in worktrees

1. Commit your work: a worktree starts from the last commit of the branch you are on,
   and does not see uncommitted changes.
2. Ask Claude for agents "in worktrees", or start a separate session with
   `claude --worktree <name>`. Each gets `.claude/worktrees/<name>/` and a branch
   `worktree-<name>`. Its pact and beads identity is set from that name.
3. Merge a finished agent from the main checkout, then remove its worktree:

   ```bash
   PACT_AGENT=orchestrator pact merge worktree-<name> --verify "mise run check"
   git worktree unlock .claude/worktrees/<name>        # only if git says it is locked
   git worktree remove .claude/worktrees/<name>
   git branch -d worktree-<name>
   ```

4. Commit `.pact/events.jsonl` and `.pact/messages.jsonl` from the main checkout.

Removing a subagent's worktree loses nothing for a later diagnosis. For a
`claude --worktree` session, run the diagnosis first: recount no longer finds its
transcript once the worktree is gone.
