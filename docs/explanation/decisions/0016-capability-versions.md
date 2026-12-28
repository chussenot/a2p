---
title: "ADR-0016: A new field needs a new version of the capability, and the former one is still served"
description: How a2p changes its API without sending a former client a field or a kind it does not know.
audience: contributors
---

# ADR-0016: A new field needs a new version of the capability, and the former one is still served

Status: Accepted. Extends [ADR-0008](0008-acp-boundary.md). Extended by [ADR-0023](0023-engine-neutral-capability.md).

## Context

The schemas of the capability `io.github.chussenot.platform.capacity` are closed: an object has no member that the schema does not name,
and codes are listed. A client may validate every answer against the version it was written for. Services need a parameter with listed
values, a reference to a connection and one outcome more.

## Decision

- **A version is a date, and its files never change** once released: `docs/ucp/<version>/`.
- **The profile declares every version the server has**, as entries of the one service, with one endpoint, and of the one capability. The platform declares those it understands.
  The server takes the latest one that both declare, and the envelope names it.
- **An answer is valid against the negotiated version**, whatever exists on the server.
- **A kind belongs to the version that introduced it.** To a client of a former version, a later kind does not exist: it is not listed,
  its Capacities are not listed, and a request that names it is answered like one that names an unknown kind.
- **A refusal that a former version has no code for** is a protocol error that it has: 403 `forbidden`, with a content that says why and names no Capacity
  of a later kind.
- **The version is that of the agent's profile**, as the server last read it, not of one call. A replay of a kind that the client still sees gets the receipt it got,
  in the envelope of the version negotiated now.
- **`2026-12-25`** adds: the members `values` and `immutable` of a parameter, the member `attachable` of a kind, the member `connection`
  of an inspected Capacity, and the outcome `in_use`.

## Alternatives not kept

- **Add optional members to `2026-12-24`.** A client that validates strictly would refuse the answer. That is the promise the schemas make.
- **A second capability for services.** Two names for one model, and an agent would negotiate twice.
- **Drop the former version.** Every agent would have to change on the same day as the server.

## Consequences

- Each version is tested with the samples of its own directory, and a test serves a client of the former version while Capacities of
  later kinds exist.
- A version is removed by an ADR, never silently.
