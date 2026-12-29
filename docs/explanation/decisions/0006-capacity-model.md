---
title: "ADR-0006: A Capacity is a file on main, and its status is computed"
description: The shared model of Capacity for three provisioning mechanisms, the phases it goes through, which system is the authority for each, and why nothing is stored.
audience: contributors
---

# ADR-0006: A Capacity is a file on main, and its status is computed

Status: Accepted. Argo CD now reads GitLab's `main` too, not the main checkout
([ADR-0009](0009-gitlab-gitops-source.md)). A kind can have several mechanisms, and a Capacity has one
([ADR-0019](0019-offerings-and-placements.md)).

## Context

`a2p serve` gives agents one contract for [Capacity](../providing-resources.md), while three
mechanisms provision it. They differ in what matters most to whoever waits:

- Terraform's pipeline reads GitLab's `main`. Argo CD reads the main checkout, which the
  owner moves, so between a merge and its effect lies a step no system does by itself.
- A pipeline ends, with a success or a failure. A reconciliation never does.
- Terraform corrects drift at the next pipeline; Argo CD and Crossplane correct it
  continuously.
- Crossplane's object can be accepted while the thing it stands for does not exist.

Hiding this behind one "done" would be wrong for at least two of them.

## Decision

- **A Capacity is `<kind>.<name>`**, and its desired state is one JSON file on `main`, with
  its owner and its parameters. One kind has one provisioning mechanism.
- **Three conditions, each with its source**, are the same for all: `Accepted` (the file is
  on `main`), `Applied` (the executing system finished with a revision that contains it),
  `Available` (the live resources match and work).
- **One phase is computed from them** by a function without input or output, from what was
  read for that very request. Nothing is stored or remembered.

| What happened | Phase | Authority |
|---|---|---|
| A merge request exists | `requested`, or `rejected` when closed | GitLab |
| It was merged | `provisioning`, awaiting execution | GitLab's `main` |
| The pipeline or the synchronisation works on it | `provisioning`, executing | GitLab, or Argo CD |
| It ended badly | `failed` | GitLab, or Argo CD |
| The object is there, its provider still works | `reconciling`, or `degraded` on an error | Crossplane, or Argo CD |
| The live resources match and work | `ready` | Kubernetes |
| They no longer match | `drifted` | Kubernetes |
| The removal was merged | `releasing`, then `released` once executed and gone | GitLab's `main`, the executing system, Kubernetes |
| An authority did not answer | `unknown` | |

- **`ready` needs the live resources.** A merged request or a green pipeline does not give it.

## Alternatives not kept

- **A database of requests and states.** It would be a second truth to reconcile with the
  first, and wrong as soon as somebody merges, closes or repairs without the server.
- **A custom resource and a controller.** The usual answer in Kubernetes, but a fourth
  reconciliation engine above three that exist.
- **One status per mechanism**, passed through. Honest, but each agent would then need to
  know Argo CD, Crossplane and GitLab.

## Consequences

- Each inspection costs several calls, and fails when GitLab does. A list has no phases.
- The history of a Capacity is as long as GitLab keeps its merge requests.
- What cannot be known:
  - who or what will move the checkout, and when;
  - which of several merges caused a failure, when one pipeline applied them together;
  - whether what runs inside a Capacity works;
  - whether GitLab finished removing a released group: Crossplane's object is gone before.
- `failed` is a fact about the last execution and not an end: the owner can run it again.
