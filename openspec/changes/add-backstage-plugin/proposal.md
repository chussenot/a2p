# Proposal

## Why

Agents request and use services, and the people who own the applications see none of it where they look: in Backstage. This change shows
every Capacity there, with its phase, its plan, what it is attached to and who owns it, without giving Backstage a way to change anything
and without making agents depend on it.

## What Changes

- `backstage/`: a workspace with three parts. A catalog module whose entity provider reads the catalog of a2p and gives Backstage one
  Resource per Capacity, with `dependsOn` for attachments. A frontend plugin with a card for those Resources and for a Component that
  names a namespace. A minimal application that runs both, for tests.
- Yarn pinned in `mise.toml`, beside the Node that is there; the checks of TypeScript inside the existing mise tasks.

## Capabilities

### New Capabilities

- `backstage-plugin`: what Backstage shows of a2p, where it comes from, and what the plugin may not do.

### Modified Capabilities

None.

## Scope

In: the provider, the card, the test application, their checks, the proof against a running server.

Out: requesting or releasing from Backstage; a scaffolder action; publishing the packages to a registry; a Backstage in the cluster;
authentication of the people who use Backstage, which is Backstage's own.

## Dependencies

`add-catalog-access`. Decision: [ADR-0015](../../../docs/explanation/decisions/0015-go-server-typescript-plugin.md).

## Impact

- `backstage/`: new, and the only place with TypeScript.
- `mise.toml`, `mise.lock`: Yarn. The tasks `lint`, `test` and `check` also run those of `backstage/`; `build` does not.
- No change of the Go code, of the API or of `.github/`.
