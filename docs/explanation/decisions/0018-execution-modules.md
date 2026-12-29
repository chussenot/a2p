---
title: "ADR-0018: Engines are modules behind one contract, and execution stays outside a2p"
description: Why a2p has one interface to its engines that renders a file and reads evidence, why it has no method to apply, no worker and no plugin, and which package may import which.
audience: contributors
---

# ADR-0018: Engines are modules behind one contract, and execution stays outside a2p

Status: Accepted. Extends [ADR-0006](0006-capacity-model.md) and [ADR-0007](0007-git-only-writes.md).

## Context

A kind of Capacity is one structure in the code. It has the agent's contract, which is parameters and what a release destroys, and also the format of a file for
Argo CD, Crossplane or Terraform. A table in the server says, by the name of the kind, how to observe it. A second engine for one kind, or a second place, has no way
in ([current state](../run-plane/current-state.md)). AWS and GCP are to come, each by Terraform and by Crossplane.

## Decision

- **Two planes.** The control plane decides, records, delivers and says what is true. The run plane executes: GitLab's runners, Argo CD, Crossplane. It is outside the
  binary and stays there. a2p gets no scheduler and no worker.
- **One contract, `runplane.Module`**, with seven functions: describe, check an offering, name the file, render it, read it back, say how to connect, observe. A module writes to nothing and
  holds no credential of a cloud.
- **No function applies.** The control plane delivers the file by merge request, for every module. An engine converges on `main`. So ADR-0007 holds for clouds too:
  two writes, and `TestOnlyWrites` as it is.
- **A module does not judge.** It returns evidence: what was executed, what exists, when that was seen. The domain makes the phase from it, by the same rules for all.
- **Compiled in.** `cmd/a2p` names the modules; offerings and placements come from the configuration ([ADR-0019](0019-offerings-and-placements.md)). A registry checks them against
  each other and against the living Capacities before the server listens.
- **The direction of imports is tested.** The server and the store import no module; a module imports neither.
- **A format has a number**, recorded with each Capacity. A module reads every format it ever wrote, and an existing file is never rewritten because a format is new.

## Alternatives not kept

- **`Apply()`, `Delete()` in the contract.** A Terraform apply ends and a reconciliation does not. A synchronous function fits neither, and calling an engine needs its
  credentials: the control plane would become the most valuable thing to steal.
- **A run plane of our own**, with a queue and workers. It would rebuild isolation, retries, logs and reviewed plans, which the engines have. The contract exchanges values, so such a
  worker can still come behind it.
- **Go plugins.** Both sides must be built with the same toolchain and the same dependencies, and a plugin cannot be unloaded.
- **Modules as processes with gRPC.** Right when someone who does not release a2p has to ship one. Nobody does. The interface is what such a protocol would carry.
- **Directories `controlplane/`, `modules/`, `adapters/`.** They would move 16,000 lines and add no boundary that a test of imports does not give.

## Consequences

- An engine that cannot start from a file on `main` does not fit. It would need another ADR, about a second way to write.
- What changes often about a cloud is a chart or a Terraform module, released apart from a2p.
- A person stays in the loop of each request, in every cloud.
- A module that is removed while Capacities use it stops the server from starting. That is meant: the alternative is to find out at the next observation.
