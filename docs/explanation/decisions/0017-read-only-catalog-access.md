---
title: "ADR-0017: A reader sees every Capacity over HTTP and can write nothing"
description: Why the server now answers someone who is not an agent, and what keeps that access from ever becoming a write.
audience: contributors
---

# ADR-0017: A reader sees every Capacity over HTTP and can write nothing

Status: Accepted. Extends [ADR-0011](0011-agent-identity.md).

## Context

Until now HTTP served agents only, each limited to its own Capacities, and administrators used the command with the database's own
authentication. Backstage runs elsewhere, must show the Capacities of every agent, and must not be able to request or release one.

## Decision

- **A reader is a third kind of caller**, beside the agent and the administrator. It is made, listed and revoked with the command, like an
  agent, and its token is shown once and stored as a digest.
- **A reader has its own path, `/catalog/v1/`, and only `GET`.** The operations for agents do not know readers: a reader's token is
  answered there like an unknown token. The operations for readers do not know agents.
- **What a reader gets is what the observer recorded**: Capacities of every agent with kind, name, owner, parameters, phase and
  references. No upstream call is made for a reader, and no Secret exists on the server to show.
- **The database refuses, not only the code.** The statements that serve a reader are selections, and its token cannot authenticate where
  a request is recorded.
- **No UCP negotiation for readers.** The catalog is not a capability that an agent negotiates; its schema is published beside the others,
  with its own version.

## Alternatives not kept

- **An agent with a policy that allows nothing.** It would still be limited to its own Capacities, and one edit of its policy would make
  it a writer.
- **Backstage reads PostgreSQL.** The tables would become an interface, and the database would be reachable from another system.
- **Backstage reads GitLab and Kubernetes itself.** It would repeat the observer, with wider credentials than the server has.

## Consequences

- A reader's token shows the names, owners and parameters of every Capacity. It is a secret, kept by whoever runs Backstage.
- Two sets of operations to keep apart, each with a test that the other's credential is refused.
