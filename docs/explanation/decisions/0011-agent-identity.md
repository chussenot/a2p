---
title: "ADR-0011: Agents are records with an id, administrators are database logins"
description: What identifies an agent, how its tokens are made, replaced and withdrawn, and why agents are managed from the command line and not over HTTP.
audience: contributors
---

# ADR-0011: Agents are records with an id, administrators are database logins

Status: Accepted

## Context

An agent was an entry in the server's configuration, identified by its name. The name is in files, annotations and commits, so
it could never change, and nothing recorded who added an agent or raised a limit.

## Decision

- **An agent is a random id, `agt-` and 32 hexadecimal digits**, that never changes. Its name, its owner and its profile can. The id fits
  wherever a name stands today, so files and resources can carry it without a new format.
- **A token has 256 random bits and is shown once.** The database has its SHA-256 digest. A slow hash would protect a guessable secret,
  and this one is not.
- **Rotation adds a credential** and ends the others, at once or after an overlap of at most 7 days. Suspension is reversible, revocation is not. All
  count from the next request, because nothing is cached.
- **A policy has versions**, and a request points at the one that allowed it.
- **An administrator is a PostgreSQL login** that belongs to `a2p_admin`. `a2p agent` connects with it and records the name that PostgreSQL
  authenticated. The server has no administrative operation.

## Alternatives not kept

- **An administrative HTTP API.** It needs identities, tokens and authorisation of its own, on a port that agents reach, for something done a
  few times a week. The package behind the command line could serve one later.
- **An administrator's name as an option or from the operating system.** Anyone can claim one.
- **Signed tokens (JWT).** Nothing to look up, but a revocation then needs a list to look up.
- **Client certificates.** Stronger, and a certificate authority to run. UCP's REST binding expects a bearer token.
- **Teams and organisations.** No use yet. The `owner` of an agent is a text.

## Consequences

- Whoever controls PostgreSQL controls a2p: this is the recovery when an administrator's credential is lost, and the
  thing to protect.
- Every request costs one query.
- To manage agents, one must reach the database. Behind a managed service that is a network rule.
