---
title: "ADR-0012: What a2p records, and what it only copies"
description: Which system is the authority for each fact, why ownership moved from Git to the database, and why events cannot be rewritten.
audience: contributors
---

# ADR-0012: What a2p records, and what it only copies

Status: Accepted. Supersedes the points "GitLab is the memory" and "The owner of a Capacity is the agent" of
[ADR-0007](0007-git-only-writes.md). Its two writes, and all that limits them, stay.

## Context

With a database beside GitLab and Kubernetes, one fact can be in two places. Each needs one owner, or the two will disagree one day and
nobody will know which is right.

## Decision

| Fact | Authority | In the database |
|---|---|---|
| Who an agent is, what it may do | database | the record |
| Who asked for what, when, under which policy | database | the record |
| Who owns a Capacity | database | the record; the file on `main` repeats the agent's id |
| Which keys were used | database | a digest, also in the commit |
| What is desired | the file on GitLab's `main` | a dated copy |
| Whether a request was accepted, and by whom | GitLab | recorded once seen, and kept when GitLab forgets |
| What was executed | GitLab's pipelines, Argo CD | a dated copy |
| Whether it works | Crossplane, Kubernetes | a dated copy |
| What happened | database, as events | the record |

- **Copies have a date and give way.** The next observation replaces them. No write is decided from a copy alone.
- **Ownership never comes from Git.** Whoever maintains the project can edit a file or a description; that must not move a Capacity to
  another agent.
- **Events are appended in the transaction of what they describe**, typed and by category. A trigger refuses changes to everyone, and the server's
  role has no right to them. PostgreSQL stamps each with the login that recorded it. Only the owner of the database could, by removing the trigger, and
  every administrator has that role: the history holds against agents and the server, not against an administrator who sets out to change it.
- **Refusals stay in the log.** They change nothing, and an agent in a loop could otherwise fill the database of all.
- **Records are kept without limit.** They hold no secret, about 1 KB each.

## Alternatives not kept

- **Events only, states computed from them.** Pure, and every question becomes a program. Here a state and its event are written together.
- **GitLab as the memory, the database as a cache.** The cache would be the only one to know the policy, the actor and the key.
- **Signing or chaining events.** Would show a change by the owner of the database. That person already controls a2p; sending events elsewhere is the better
  answer, and `a2p audit --json` allows it.

## Consequences

- A restored backup also restores rights that were withdrawn since. Reviewing them is a step of the procedure.
- Losing the database loses the history; `a2p registry import` finds Capacities, owners and requests again from Git, not policies, tokens or
  observations.
- The id in Git is what makes that recovery possible, and why it is there.
