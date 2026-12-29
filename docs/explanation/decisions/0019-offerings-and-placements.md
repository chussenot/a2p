---
title: "ADR-0019: An operator declares offerings and placements, a policy opens them, and the agent never names a place"
description: How a kind can be provided in several ways and places without changing what an agent asks for, and why a new line of configuration gives nobody anything.
audience: contributors
---

# ADR-0019: An operator declares offerings and placements, a policy opens them, and the agent never names a place

Status: Accepted. Extends [ADR-0014](0014-services-and-attachments.md). A placement can be in another cluster since [ADR-0025](0025-several-clusters.md).

## Context

Today a kind has one engine, one cluster and plans written in the code. With accounts and projects of two clouds, someone has to say which way of providing a kind exists, where, and
for whom. An agent must be able to choose what it gets and must not choose an account, a role, a cluster or an engine.

## Decision

- **A type is a kind; an offering is one of its plans.** `postgresql.small` was already how a request reads. The code owns the kind, because it is a published contract. The operator owns the
  offerings: a plan, its description, its settings, the module that makes it, the placements it can be made in.
- **Same kind, same contract.** Two things share a kind only if they have the same parameters, the same way to connect and the same client library. Otherwise the kind, or the plan with its
  stated interface, tells them apart. There is no kind for "messaging".
- **A placement is a name** for a cloud account or project with a region, or for a cluster, with its provider, residency and environment. It holds no role and no
  credential. Those are the run plane's.
- **The control plane chooses it**: the first placement of the offering that the agent's policy lists. It is recorded with the Capacity and never changes. Neither does what the name stands for: the server records account and region at the first use.
- **A policy lists placements.** One without that list has `local`, the cluster of today. So configuration alone gives nobody anything: an administrator has to open a placement, and that is
  recorded.
- **The path of the file names the module and the placement**, so that Git alone still rebuilds the registry: `capacity/<module>/<placement>/<kind>/<name>.json`. The directories of today stay as they are,
  for the placement `local`.
- **A plan's settings are written into the file**, and read back from it. Changing an offering changes no Capacity, and neither does a change that an agent requests: it keeps the settings that the file has. New ones reach a Capacity by a rollout, which is a merge request of the operator.
- **A plan has no silent audience.** A policy without a list of plans allows those of the code, as today. A plan that the configuration adds is refused until a policy names it, in `local` too.

## Alternatives not kept

- **The agent names a region or a cloud.** Then it decides on cost and residency, and every client must change when an account does.
- **A score, or the cheapest cloud.** Not explainable in a review, and it needs prices that nobody maintains. An ordered list says the same and can be read.
- **Another placement when the first one is down.** An outage would move data to another country.
- **Offerings in the database.** They would need an administration, a history and an export. In a file they have a review and a history already.
- **Execution plan as an object.** The decision is a row, the inputs are the file, the rest is the description of the module.

## Consequences

- The configuration of all servers must agree in the end. Until then, a server delivers and observes only what it has the module, the format and the placement for, and leaves the rest to the others.
- What a request will write is recorded with it, so a configuration that changes before the delivery does no harm.
- An offering that is removed makes nothing new. The Capacities that it made go on, because the module, the format and the settings are theirs. A module or a placement cannot be removed while Capacities use it: the server does not start.
- Moving a Capacity is making another one and moving its data. a2p does not help with the second part.
