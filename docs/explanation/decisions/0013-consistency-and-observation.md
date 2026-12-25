---
title: "ADR-0013: Record first, deliver from the record, observe in the background"
description: How a2p keeps its database and GitLab in step without a common transaction, and how it follows what becomes of a request.
audience: contributors
---

# ADR-0013: Record first, deliver from the record, observe in the background

Status: Accepted. Supersedes the point "The branch name is the lock" of [ADR-0007](0007-git-only-writes.md).

## Context

A request is a row in PostgreSQL and a branch and a merge request in GitLab. No transaction spans both, and each can fail, or succeed without
its answer arriving, at any point. Several servers may run.

## Decision

- **Record, then deliver.** The request is committed as `queued` before GitLab is asked for anything. The row is the outbox: a server takes a
  lease on it, at once for the agent that waits, or later for one that does not.
- **Every step can be repeated.** The branch has the request's id, so GitLab makes it once; every attempt after the first begins by looking for the
  merge request by that branch, in any state. Wherever it was interrupted, the next attempt ends at the same place.
- **`main` is the last word.** A request is not given up, and its Capacity not ended, before its commit was looked for on `main`.
- **Leases, not locks.** 60 seconds, with a deadline of 45 for the work, and a counter that every write must match. Decisions carry GitLab's own time, and an older one is ignored. A server that dies holds nothing up for
  longer than that.
- **PostgreSQL decides between competitors**, by unique indexes, not the branch name.
- **One call follows all merge requests**, every 5 seconds, by the time of their last change. After any stop, it goes on from where it was.
- **Capacities are observed in the background**, every 5 to 60 seconds, and agents read the result with its date. After 3 minutes without one the
  answer is `unknown`, not the old state.

## Alternatives not kept

- **GitLab first, then the database.** A crash between the two leaves a merge request nobody knows.
- **An outbox table and a message broker.** The request's row already says all there is to do, and there is one consumer.
- **Accepting requests while GitLab is down.** The checks that need `main` could not be made, and the agent would learn of a refusal minutes later. It gets a 503
  and nothing is recorded.
- **Webhooks from GitLab and watches on Kubernetes.** Faster, but each can miss something, so the polling would stay beside them. They can be added as a way to
  observe earlier.
- **One elected leader.** The rows are the unit of work; a leader adds an election and leaves the others idle.

## Consequences

- A request that was answered 503 `outcome_unknown` is delivered anyway. The same key gives its receipt.
- A state can be up to a minute late, where it was live. The date is in the answer.
- GitLab can still make two merge requests for one branch, when it is slower than the server's patience. They have the same commit; the merged one counts, else the open one.
