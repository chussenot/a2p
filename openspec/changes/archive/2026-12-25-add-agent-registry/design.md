# Design

## Data

```mermaid
erDiagram
    agent ||--o{ credential : has
    agent ||--|{ policy : "versions of"
    agent ||--o{ event : concerns
    credential ||--|| credential_use : "last used"
    agent {
        text id PK "agt-<32 hex>, never changes"
        text name UK "can change"
        text owner "who answers for it"
        text description
        text profile UK "address of its UCP profile; null only after a recovery"
        text status "active, suspended, revoked"
        int policy_version
        timestamptz created_at
        timestamptz updated_at
        text created_by
    }
    credential {
        text id PK "crd-<32 hex>"
        text agent_id FK
        bytea digest UK "SHA-256 of the token"
        timestamptz created_at
        text created_by
        timestamptz expires_at "null: until revoked"
        timestamptz revoked_at
    }
    credential_use {
        text credential_id PK
        timestamptz last_used_at "to the minute"
    }
    policy {
        text agent_id PK
        int version PK
        jsonb document
        timestamptz created_at
        text created_by
    }
    event {
        bigint id PK
        timestamptz at
        text type
        text category
        text actor_type
        text actor_id
        text recorded_by "the login, set by PostgreSQL"
        text agent_id
        text capacity_uid
        text request_id
        text correlation_id
        text source
        text previous_state
        text new_state
        text outcome
        text error_class
        jsonb data
    }
```

- Identifiers are a prefix and a random UUID without hyphens (`uuid` of Go's standard library). They fit the pattern
  of an agent's name, so they can stand where files and annotations hold a name today. A name may not look
  like one: `agt-` is refused as a beginning.
- `owner` is free text of 1 to 200 characters: a person or a team. It answers "who owns that agent", nothing else.
- A policy is never edited: a change adds a version. A request will point at the version that allowed it.
- The document of a policy is today's object: `{"max_open_changes": 5, "kinds": {"namespace": {"max": {...}}}}`, checked by
  the same code. A policy for an organisation would be one more place to look before this one.

The server's role may read these tables, insert events that are not of the category `administration`, and say in `credential_use` that a credential was used, a table of
its own because who may write to a row may also lock it, and could hold up a revocation. PostgreSQL writes the time, and no act of an administrator reads it. It cannot change an
agent, a credential or a policy: PostgreSQL refuses, so no fault of the server lets an agent widen its rights.

Who has the server's password can still use up what PostgreSQL shares between sessions, its memory for locks above all. The role may open 50 of the
100 connections. Against the rest, end its sessions: stop the servers, or delete the pod.

`type` and `actor_type` have one form, lower-case words, so that no event passes for another. `a2p agent inspect` shows
`recorded_by`, which PostgreSQL writes, and quotes what is not printable.

## Tokens

- `a2p_` and 32 random bytes in hexadecimal. The prefix lets secret scanners find one. Tokens given before stay valid.
- The database has the SHA-256 digest only. A slow hash protects guessable secrets; this one has 256 bits.
- The lookup is by digest, then the stored digest is compared in constant time.
- The token is the only line on standard output, once; the rest goes to standard error. It cannot be shown again.
- `rotate-token` makes a new one. The others end at once, or after `--overlap 1h` (at most 7 days), so that an agent
  can change over. `inspect` shows when each was last used. `revoke-token` ends one at once.

## Life of an agent

```mermaid
stateDiagram-v2
    [*] --> active: create, import
    active --> suspended: suspend
    suspended --> active: reactivate
    active --> revoked: revoke
    suspended --> revoked: revoke
    revoked --> [*]
```

| State | Its requests get | Its Capacities |
|---|---|---|
| active | the answer | live |
| suspended | 403 `forbidden`, "This agent is suspended." | unchanged, kept observed |
| revoked | 401 `unauthorized`: all its credentials were revoked | unchanged; an administrator removes their files from `main` |

Nothing is cached: each request reads the credential, the agent and the policy in one query, so a change counts from
the next request, on every server.

## Administrators

An administrator is a login role of PostgreSQL that belongs to `a2p_admin` (`add-database`). `a2p agent` connects with
that person's connection string and records `session_user`: PostgreSQL authenticated the name, and no option can
set another. There is no administrative endpoint in the server, so none can be attacked through it.

Compared with an administrative HTTP API: that would need its own identities, sessions and authorisation, reachable from
the network, for an act done a few times a week. If a console is wanted later, it can call the same package.

First administrator and recovery: `scripts/database.sh setup` and `admin NAME`, by whoever controls PostgreSQL. With a managed
service, the documentation gives the two SQL statements.

Every command takes `--database FILE`, or `A2P_DATABASE_URL_FILE`. An agent is named by its name or its id.

## Events

An event is written in the transaction of the act it describes: both or neither. A trigger refuses `UPDATE`,
`DELETE` and `TRUNCATE` for every role, and the server's role has only `SELECT` and `INSERT`, the latter not for `id` and `at`: it could otherwise
use up the next ids, and no revocation could be recorded, thus none made. A second trigger sets `recorded_by` to
`session_user`, whatever was sent. It refuses the category `administration` and the actor type `administrator` from a login that does not belong to
`a2p_admin`, and the types below belong to that category alone: a fault of the server
cannot invent an administrator's act. Each change that adds types lists them in a constraint. (Tried on PostgreSQL 18; a restore creates triggers after the data, so it keeps the names.)

| Type | Category | `data` |
|---|---|---|
| `agent.created`, `agent.imported`, `agent.updated` | administration | the fields, before and after |
| `agent.suspended`, `agent.reactivated`, `agent.revoked` | administration | |
| `policy.changed` | administration | versions, documents before and after |
| `credential.created`, `credential.expiring`, `credential.revoked` | administration | credential id, end |

Categories: `intent`, `administration`, `gitlab_write`, `gitlab_observation`, `provider_observation`, `lifecycle`; later changes add
their types. Never in an event: a token, its digest, a header, an idempotency key or its digest. Values come from typed fields, not
from whole requests.

**Retention.** Events, policies, agents and requests are kept without limit. A purge is an act of the database's owner, which every administrator is,
and who must first disable the trigger; a2p has no command for it. An event takes about 1 KB.

## Server

- `database.url_file` is required; `agents` in the configuration stops the start with a message that names `a2p agent import`.
- At the start: connect, check the version of the schema; otherwise exit 1.
- When the database does not answer: 503 `upstream_unavailable` for every operation, since nobody can be authenticated; `/readyz` names
  `database`; `/healthz` stays 200. Nothing falls back to memory. It works again when the database does.

## Migration

1. `scripts/database.sh setup`. 2. `a2p agent import --config config.json`: one agent per entry, with its digest and its limits, owner
`imported`; one that exists with the same digest is left alone, so it can be repeated. 3. Remove `agents` and add `database` to the file. 4. Restart.
Going back: the former binary with the former file; nothing it needs was changed.

## Tests

One per scenario, on PostgreSQL. A test reads every column of every table after a run of each command and finds neither the token nor its hexadecimal
part. Another sends each statement the server must not run with the server's role.

## Documentation

ADR-0011; `how-to/manage-agents.md`; `reference/cli.md`; a configuration reference; `run-the-server.md` (upgrade).
