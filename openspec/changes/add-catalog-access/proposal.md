# Proposal

## Why

Backstage must show the Capacities of every agent. Nothing gives that today: an agent sees its own, and an administrator needs a login of
the database. A caller is needed that reads everything and can change nothing, whatever happens to its token.

## What Changes

- A reader: a third kind of caller, made, listed and revoked with `a2p reader`, with a token shown once.
- `GET /catalog/v1/capacities`: the living Capacities of every agent, as the observer recorded them, with their references and what they
  depend on. `GET /catalog/v1/kinds`: the kinds and their descriptions.
- Nothing for agents changes.

## Capabilities

### New Capabilities

- `catalog-access`: who a reader is, what it reads, in which form, and what keeps it from writing.

### Modified Capabilities

- `agent-access`: who reads a Capacity over HTTP beside its owner.
- `serve-command`: the request log names a reader.
- `ucp-discovery`: the catalog is not an operation of the capability.
- `capacity-observation`: the catalog too is answered from the database alone.

## Scope

In: the reader, the two operations, their schema, the proof that a reader cannot write and an agent cannot read the catalog.

Out: Backstage itself, which is `add-backstage-plugin`; history and events for readers; filters other than paging; a reader limited to
some agents.

## Dependencies

`add-redis-service`, for `connection` and attachments. Decision:
[ADR-0017](../../../docs/explanation/decisions/0017-read-only-catalog-access.md).

## Impact

- Code: `internal/store` (one migration: the table of readers), `internal/server`, `cmd/a2p`.
- `docs/catalog/v1/`: the schema and the OpenAPI document of the catalog, published with the others.
- `docs/ucp/`: unchanged. The catalog is not part of the capability.
- No new right in GitLab or Kubernetes: a reader's answer makes no upstream call.
