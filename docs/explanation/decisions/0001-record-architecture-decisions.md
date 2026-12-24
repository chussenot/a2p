---
title: "ADR-0001: Record architecture decisions"
description: Decisions that are expensive to reverse are written down, one per file.
audience: contributors
---

# ADR-0001: Record architecture decisions

Status: Accepted

## Context

Much of this project is built by agents in short-lived sessions. A reason that is
not in the repository is lost with the session that had it.

## Decision

A decision that is expensive to reverse gets an ADR in this directory, numbered,
with context, decision and consequences. That includes a change of language, a
data model or a new runtime dependency. An ADR is not edited after it is accepted:
a later one supersedes it.

## Consequences

A pull request that makes such a change carries its ADR. Smaller choices stay in
commit messages and code.
