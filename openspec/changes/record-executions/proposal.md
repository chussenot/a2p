# Proposal

## Why

The registry says which pipeline executed a request, in two columns that only Terraform fills. It does not say which module made a Capacity, in which format, or which revision an engine
worked on and since when. With one engine per kind that could be derived; with several it is a decision, and a decision that is not recorded is lost at the next upgrade.

## What Changes

- With each Capacity: the module that makes it and the format of its file, recorded in the transaction that accepts it, and filled in for those that exist.
- With each request: the *execution* that counts for it, whatever the engine: its id, address, revision, begin and end.
- The events that conclude a request name the execution that did, for every engine, so that a retry can be seen afterwards.
- Modules read the format of a file, and may have several. Each has one today.
- The administrator's history shows module, format and execution. The agent's API does not change.

## Capabilities

### New Capabilities

- `capacity-execution`: what is recorded of how a Capacity was executed, and how it relates to requests.

### Modified Capabilities

- `run-plane`: a module says which formats it reads and writes, and the registry refuses to start without the module of a living Capacity.
- `capacity-observation`: the execution is recorded for every engine, not only the pipeline of Terraform.

## Scope

In: the database, the contract's `Run` and `Format`, the three modules, the history of an administrator.

Out:

- Placements (`add-offerings-and-placements`, which adds the column).
- Evidence that has a date of its own, and outputs: with the first engine that cannot be read live (`run-terraform-per-capacity`).
- A table of executions. One request has one that counts; the others are events.
- A plan as an object, a queue, a lease of an execution: engines have them.

## Dependencies

`separate-run-plane`.

## Impact

- Migration `0009`, which only adds: the former server works on the new schema, as `database` requires.
- `internal/runplane`, `internal/store`, `internal/server/observer.go`, `cmd/a2p` (`capacity show`).
