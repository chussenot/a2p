# Proposal

## Why

An agent is an entry of `config.json`: a name, a digest, a profile, limits. To add one, change its limits or
withdraw its token, somebody edits a file and restarts the server. Nothing says who did it, when, or what the
limits were last month. The name is the identity, so an agent can never be renamed, and two servers can
disagree about who may do what.

## What Changes

- Agents, credentials and policies in the database, each agent with an identity that never changes.
- `a2p agent create | list | inspect | update | rotate-token | revoke-token | suspend | reactivate | revoke | import`,
  run by an administrator that PostgreSQL authenticates.
- An append-only table of events, which records each of these acts.
- `a2p serve` needs the database and no longer reads `agents` from its configuration (**breaking** for the
  configuration file). Existing tokens keep working: `import` takes their digests over.

## Capabilities

### New Capabilities

- `agent-registry`: the life of an agent, its credentials and its policy, and who may manage them.
- `audit-trail`: what an event is, and why it cannot be rewritten.

### Modified Capabilities

- `agent-access`: agents, bindings and policies come from the registry.
- `serve-command`: configuration, readiness, and the end of "no state of its own".
- `ucp-discovery`: which profile addresses may be fetched.

## Scope

In: the registry, its command line, authentication and policy from it, the events of administration.

Out: an administrative HTTP API; organisations, teams and shared policies; labels; tokens that expire by themselves
outside a rotation; single sign-on. Ownership of Capacities still goes by name until `add-request-registry`,
which is why `update` cannot rename yet.

## Dependencies

`add-database`.

## Impact

- Code: `internal/store`, `internal/server/config.go`, `cmd/a2p`. `scripts/a2p.sh setup` creates `alice` in the registry.
- Decision: [ADR-0011](../../../docs/explanation/decisions/0011-agent-identity.md).
