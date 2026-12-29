---
title: "ADR-0025: One a2p reads several clusters"
description: Why a placement can name another cluster that a2p reads with a token of its own, and why there is not an a2p in each cluster.
audience: contributors
---

# ADR-0025: One a2p reads several clusters

Status: Accepted. Extends [ADR-0019](0019-offerings-and-placements.md).

## Context

a2p reads what became of a Capacity in the cluster where it runs. An environment that must not reach another one has a cluster of its own, and so has a cloud whose identities are bound to its clusters. Agents and their Capacities are still one list, and an agent does not choose a place.

## Decision

- **The configuration lists clusters by name**, each with an address, an authority and the file of a token that can only `get`. A placement names one, or is in the cluster of a2p.
- **A module is given the reader of one cluster** with each question, that of the Capacity's placement. It has no other.
- **Each cluster has its own observers**, so that waiting for a silent or slow one does not hold up what is in the others.
- **The cluster is part of what a placement's name stands for**, for ever, and is recorded with the first Capacity in it: the table `placement` has it since migration `0011`.
- **What is used together is in one cluster.** An attachment or an access whose namespace is in another cluster than its service's placement is refused.

## Alternatives not kept

- **An a2p in each cluster.** Each has its database, its agents and its address. Someone has to tell agents which one to ask, which is a choice of the place.
- **Something in each cluster that reports to a2p.** a2p would need an address for writing, and an identity for each reporter, whose word it could not check. It is worth it when a cluster cannot be reached from a2p at all.
- **One Argo CD for all clusters.** It would hold a credential that can write in each of them. Now each cluster has its own, which reads Git, and none is trusted by another.

## Consequences

- a2p must reach the API of each cluster, over a private path in production.
- One more token to renew for each cluster. It is read again at each call, so its renewal needs no restart.
- What reads a2p's configuration knows the addresses of all clusters. It can write in none.
