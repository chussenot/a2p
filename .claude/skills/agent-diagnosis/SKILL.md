---
name: agent-diagnosis
description: Diagnose how the agents worked in this session with recount and publish the result to the private Agent diagnosis artifact. Use when the Stop hook asks for it, after a multi-agent run, or when the user asks how the agents are doing.
---

# Agent diagnosis

Artifact slug: `bdbd3a33-6a02-42db-9547-9118f6037cd0`. It is private to the repository's owner. Its
`data.json` is the only history; nothing about sessions is committed here, because
this repository is public.

1. **Measure.** `recount friction --repo .` and read every finding's evidence.
   If the pact ledger has events, also run
   `pact audit --json | recount testify --repo .`.
2. **Judge.** For each finding, open the transcript lines it cites and decide whether
   it is a real problem. recount's `POSSIBLE` is a question, not a fact; a failed
   `ls` is not friction. Look for what cost turns: repeated failures with one cause,
   retries, rereads after a compaction, lease waits, missing tools or permissions.
3. **Write** `diagnosis.json` in the scratchpad:

   ```json
   {"headline": "One sentence with the main finding, under 90 characters",
    "actions": [{"problem": "What went wrong, with its count", "fix": "The change that prevents it", "bead": ""}]}
   ```

   At most three actions, each one a change to the harness, a skill, `CLAUDE.md` or a
   habit. None is a valid answer. No secrets, no command lines, no personal data. If
   a problem was already in an earlier session's record, file it with
   `bd create` (check `bd list` first) and put the id in `bead`.
4. **Merge.** On its own, not in parallel with other calls: recount counts a call in
   progress as unanswered. Read `data.json` from the artifact with the claude-artifacts
   `read_file` tool (`paths`, so that it is saved as a file), copy it to the
   scratchpad, then:

   ```bash
   scripts/agent_report.py <scratchpad>/data.json <scratchpad>/diagnosis.json
   ```

   If the read fails, stop and say so. Never publish a `data.json` that was not
   merged into the current one: that erases the history.
5. **Publish** `data.json` alone with `publish_files` (mode `patch`), with the slug and
   the `base_version` from `get_artifact`. Add `index.html` from this directory only
   if it changed. On a conflict, start again from step 4.
6. **Report** one line: the headline and the link.

Without the claude-artifacts tools, or when the artifact is not yours to edit, do
steps 1 to 3 and give the diagnosis in the reply. Do not create another artifact.
