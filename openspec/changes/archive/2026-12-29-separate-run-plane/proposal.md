# Proposal

## Why

What an agent can ask for and how an engine makes it are one structure in the code, and the server observes each kind through a table that it keeps itself. A second engine for a
kind, or a second place, has no way in, and AWS and GCP need both. This change draws the line between the control plane and the run plane inside the binary, for the nine kinds that exist, without a
difference that anyone can see.

## What Changes

- One contract between the control plane and an engine, `runplane.Module`: describe, name the file, render, read back, say how to connect, observe.
- Three modules behind it, `terraform`, `crossplane` and `argocd`, which take over the file formats of `internal/capacity` and the observation of `internal/server`.
- A registry that `cmd/a2p` fills by name, and that is checked before the server listens.
- `internal/capacity` keeps the contract of each kind, as data, and knows no engine.
- A conformance test that every module passes, and a test of the direction of the imports.
- Nothing changes in the API, the files on `main`, the messages, the database, the configuration, the commands and the rights of the server.

## Capabilities

### New Capabilities

- `run-plane`: what a module is and may not do, what it says of a Capacity, and what is checked at the start.

### Modified Capabilities

None. That is the point: every requirement of the 24 specifications stays as written.

## Scope

In: the move, the contract, the registry, their tests.

Out:

- Offerings, placements and more than one module for a kind (`add-offerings-and-placements`).
- What is recorded about an execution (`record-executions`).
- A split of the package `server`. Its handlers and its delivery do not depend on each other today, and moving 12,968 lines of tests proves nothing.
- A change of any file format, chart or pipeline.
- A run plane process, a queue, plugins ([ADR-0018](../../../docs/explanation/decisions/0018-execution-modules.md)).

## Dependencies

None. It is the first of eleven changes ([phases](../../../docs/explanation/run-plane/migration.md#phases)).

## Impact

- Code: new `internal/runplane` with `terraform`, `crossplane`, `argocd` and `runplanetest`; `internal/capacity`, `internal/server`, `internal/store` and `cmd/a2p` get smaller or change calls.
- No migration of the database, no chart, no right, no schema.
- `scripts/e2e.py`: unchanged. It is the acceptance test.
