# Design

## The reader

A reader has an id that begins with `rdr-`, a name with the rules of an agent's name, which begins with neither `rdr-` nor `agt-`, so
that a command can take an id or a name, and tokens with the rules of an agent's tokens:
256 random bits, printed once, alone on standard output, kept as a SHA-256 digest. Its tokens begin with `a2pr_`, where an agent's begin with
`a2p_`, so that a token in a wrong place is recognised by eye and by a scanner. The table of readers and the table of their credentials are apart from the
agents': a reader has no policy, no profile and no Capacity, and no query for agents can return one.

`a2p reader create --name <name> [--description <text>]`, `list`, `inspect <reader>`, `rotate-token <reader> [--overlap <duration>]`
and `revoke <reader>` need an administrator's connection. A creation, a rotation and a revocation are recorded as events of the category `administration`, like those of
`a2p agent`: `reader.created`, `reader.credential_created`, which names the credentials that end and when, and `reader.revoked`, which names those
it ended, with the reader's id in the data and no agent, found with
`a2p audit --type`; `list` and `inspect` only read. The server's database role can read the readers and their digests, and change neither. A
revocation takes effect at the next call.

## The operations

Under `/catalog/v1/`, on the listener of the server:

| Operation | Answer |
|---|---|
| `GET /catalog/v1/capacities?limit=<n>&after=<cursor>` | `{"capacities": [...], "next": "<cursor>"}`, ordered by kind, then name; `limit` from 1 to 500, 100 without one, `invalid_request` outside; `next` is absent on the last page |
| `GET /catalog/v1/kinds` | `{"kinds": [...]}`: name, description, provisioner, and `attachable`, always `true` or `false` |

A Capacity of the catalog has: `id`, `kind`, `name`, `owner` with the `id` and the `name` of the agent, `provisioner`, `parameters`,
`phase`, `reason`, `observed_at`, `on_main`, `connection` when its kind has one, `depends_on`, the ids of the Capacities that its
parameters name, `[]` when they name none, and `merge_request`, the address of the merge request of its latest request, whatever its
state, absent while there is none. It is the row that the observer wrote, read with the
rule of agents: a phase older than three minutes is `unknown`.

The list has the living Capacities of the registry: from the acceptance of a creation until the end was observed. One whose request
has not reached GitLab yet is there, not on `main`, without `merge_request`. A page is one selection, so a
Capacity that changes between two pages can be seen in its former or its new state, never twice: the order is by kind, then name, which no change of a Capacity alters, so a name that ends and is requested again during a traversal is given once. The token is
checked before the parameters. Until the first observation an entry has the phase `unknown`, the reason `not_observed` and no
`observed_at`; its parameters are those an inspection gives its owner, and what an inspection answers `not_found` is not listed.

Every other method is 405 with `Allow: GET`, decided before the token is looked at. Another path under `/catalog/v1/` is 404,
whatever the token. The catalog is not an operation of the capability: it has no `UCP-Agent` header and no envelope. Errors are JSON with `code` and `content`: 400
`invalid_request` for a `limit` or a cursor that cannot be read, 401 `unauthorized` with `WWW-Authenticate: Bearer` as for agents, 404 `not_found`, 405 `method_not_allowed`, 500 `internal_error`, 503
`unavailable` when the database does not answer. `HEAD` is a method like the others: 405. The request log of such a call has the key `reader` with the reader's name, and no key `agent`.

An unknown query parameter is ignored, and the first value of a repeated one counts. A 503 has no `Retry-After`. Without a token the
answer is 401 also while the database is down, as for agents. The version of the owner's profile plays no part: an entry is what an
inspection in the latest version would give, so the `redis` of an agent that negotiates `2026-12-24` is in the catalog.

## What keeps a reader from writing

1. The mux of the catalog has `GET` routes only, and authenticates readers only: a token is looked up among readers' credentials and
   nowhere else. The mux of the agents looks among agents' credentials and nowhere else.
2. A reader's request does all its statements in one transaction that PostgreSQL opened `READ ONLY`. A statement that writes fails there
   with the SQLSTATE 25006, whatever the code asked for. Authentication writes nothing: no "last used" column.
3. The handlers of the catalog get no client of GitLab or Kubernetes. A test compiles them against an upstream that fails every call.

## Schema

`docs/catalog/v1/catalog.json` and `docs/catalog/v1/rest.openapi.json`, closed like those of the capability: a new member is `v2`,
beside `v1`. The samples of the tests are validated against them.

## Proof

`scripts/e2e.sh catalog`, on the cluster. The scenario makes a namespace, a redis and an attachment of one agent and a namespace of
another, and releases them at its end:

1. `a2p reader create` prints a token, and `a2p reader rotate-token` another, which is the one used from here; the catalog lists the Capacities of both agents; the attachment depends on the redis and on the
   namespace; no answer has a value of a Secret.
2. `HEAD`, `POST`, `PUT`, `PATCH` and `DELETE` on both paths are 405, and nothing is recorded.
3. The reader's token gets 401 on every operation for agents; an agent's token gets 401 on the catalog.
4. Paging with `limit=1` gives every Capacity once.
5. `a2p reader revoke`: the next call is 401.
6. None of the reader's two tokens and of the agents' tokens is in a table, a log or an answer.
