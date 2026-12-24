---
name: agent-diagnosis
description: Diagnose how the agents worked in this session with recount and publish the result to the private Agent diagnosis artifact. Use when the Stop hook asks for it, after a multi-agent run, or when the user asks how the agents are doing.
---

# Agent diagnosis

Artifact slug: `bdbd3a33-6a02-42db-9547-9118f6037cd0`. It is private to the repository's owner. Its
`data.json` is the only history; nothing about sessions is committed here, because
this repository is public.

1. **Read the history.** Download the artifact's `data.json` with the claude-artifacts
   `read_file` tool (`paths`, so that it is saved as a file) and copy it to the
   scratchpad. If that fails, do not publish: a `data.json` that was not merged into
   the current one erases the history.
2. **Measure.** From the main checkout (`git worktree list`, first line), whose
   pact ledger is the live one: `recount friction --repo .`, and read every finding's
   evidence. If the ledger has events, also run
   `pact audit --json | recount testify --repo .` and
   `pact audit --check topology --expect worktrees`. `recount explain --repo . --event-id
   <id>` gives the transcript behind one event. `scripts/resources.py summary` gives
   what the machine went through (bytes; `cpu_over_secs` is the time with more than
   twice as many tasks as cores).
3. **Judge.** For each finding, open the transcript lines it cites and decide whether
   it is a real problem. recount's `POSSIBLE` is a question, not a fact; a failed
   `ls` is not friction. Look for what cost turns: repeated failures with one cause,
   retries, rereads after a compaction, lease waits, missing tools or permissions,
   corrections by the user. The machine is a cause too: minutes short of cores while
   several worktrees were open (`machine-cores`: fewer agents building at once),
   memory at the peak above 80% (`machine-memory`), under 8 GB of disk left
   (`machine-disk`), or work waiting for the disk more than 20% of the time.
4. **Write** `diagnosis.json` in the scratchpad:

   ```json
   {"headline": "One sentence with the main finding, under 90 characters",
    "actions": [{"key": "short-stable-name", "problem": "What went wrong, with its count", "fix": "The change that prevents it", "bead": ""}]}
   ```

   - `key` is how a problem is recognised again. Reuse the key of an earlier record, or
     of `.claude/improvements.json`, when it is the same problem.
   - At most three actions, each a change to the harness, a skill, `CLAUDE.md` or a
     habit. None is a valid answer. No secrets, command lines or personal data.
   - If this session was diagnosed before, keep the actions that still hold.
   - `bead` is for a problem only the owner can solve: file it with `bd create`
     (check `bd list` first) and put the id there.
5. **Merge**, on its own and not in parallel with other calls, because recount counts
   a call in progress as unanswered:

   ```bash
   git fetch -q origin main
   scripts/agent_report.py <scratchpad>/data.json <scratchpad>/diagnosis.json
   ```

6. **Publish** `data.json` alone with `publish_files` (mode `patch`), with the slug and
   the `base_version` from `get_artifact`. Add `index.html` from this directory only
   if it changed. On a conflict, start again from step 1.
7. **Improve.** If step 5 printed an `improve:` or `evaluate:` line, run the
   `self-improve` skill.
8. **Report** one line: the headline and the link, and any pull request opened.

Without the claude-artifacts tools, or when the artifact is not yours to edit, do
steps 2 to 4 and give the diagnosis in the reply. Do not create another artifact.
