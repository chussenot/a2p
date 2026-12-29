# catalog-access Specification

## Purpose

How something that is not an agent, such as Backstage, reads which Capacities exist: the catalog, and the readers whose tokens open it. This specification covers what the catalog says and never says, that a reader can change nothing, and that readers leave the database to the agents.

## Requirements

### Requirement: Readers
A reader SHALL be a caller that is neither an agent nor an administrator, with an id that begins with `rdr-` and never changes, a unique name that begins with neither `rdr-` nor `agt-`, and no policy, profile or Capacity. Only an administrator SHALL make, list, inspect, rotate or revoke readers, with `a2p reader`. A revocation SHALL be final, as an agent's. `list` and `inspect` SHALL print what `a2p agent` prints of an agent, without owner, policy, profile and last use, revoked readers included.

#### Scenario: Created
- **WHEN** an administrator runs `a2p reader create --name backstage`
- **THEN** the token is printed once, alone on standard output, and `a2p audit --type reader.created` shows an event with the administrator and the reader's id, and no token

#### Scenario: Revoked
- **WHEN** an administrator revokes a reader
- **THEN** its next call is answered with 401, and `a2p reader rotate-token` refuses it

### Requirement: The administration of readers is recorded
A creation, a rotation and a revocation of a reader SHALL each be an event of the category `administration`, of the types `reader.created`, `reader.credential_created` and `reader.revoked`, with the administrator as its actor, the reader's id in its data, and no agent. The data of `reader.credential_created` SHALL name the credentials that end and when; that of `reader.revoked`, those it ended.

#### Scenario: Rotation in the trail
- **WHEN** an administrator rotates the token of a reader and runs `a2p audit --type reader.credential_created`
- **THEN** the event has the administrator, the reader's id, the id of the new credential and that of the one that ends with its time, and no token or digest

### Requirement: Token of a reader
A reader's token SHALL follow the rules of an agent's token: 256 random bits, printed once, kept as a digest, rotated at once or with an overlap of at most 7 days. It SHALL begin with `a2pr_`. The server's database role SHALL NOT be able to make or change a reader or a credential of one.

#### Scenario: Rotated with an overlap
- **WHEN** the token of a reader is rotated with an overlap of one hour
- **THEN** both tokens work until then, and only the new one afterwards

#### Scenario: Server's role
- **WHEN** the server's database role is used to make a reader, to change one, or to make or end a credential of one
- **THEN** PostgreSQL refuses

#### Scenario: Search after use
- **WHEN** a reader was created, used and rotated, and every table, log and answer is searched
- **THEN** no token is found

### Requirement: The catalog lists every living Capacity
`GET /catalog/v1/capacities` SHALL give a reader the living Capacities of every agent, from the acceptance of their creation until their end was observed, in pages, each with its id, kind, name, owner, provisioner, parameters, phase, reason, time of observation, whether it is on `main`, and its `connection` when it has one. `GET /catalog/v1/kinds` SHALL give the kinds with their descriptions.

#### Scenario: Capacities of two agents
- **WHEN** two agents each have a namespace and a reader lists the catalog
- **THEN** both are in the list, each with the id and the name of its owner

#### Scenario: Ended Capacity
- **WHEN** a Capacity was observed `released`, also while a change of it is open, or its creation was rejected
- **THEN** it is not in the catalog

### Requirement: Pages of the catalog
The answer SHALL be `{"capacities": [...], "next": "<cursor>"}`. `limit` SHALL be from 1 to 500, 100 without one, and `invalid_request` outside; `after` SHALL be the `next` of the former page, which is absent on the last. The order SHALL be by kind, then name, so that one traversal gives an id once at most. The token SHALL be checked before the parameters.

#### Scenario: Limit too large
- **WHEN** a reader sends `limit=501` or `limit=0`
- **THEN** the answer is 400 `invalid_request`: a limit is not rounded

#### Scenario: Query that is not well formed
- **WHEN** a reader sends `limit=%zz`
- **THEN** the answer is 400 `invalid_request`, and not the first page

#### Scenario: Bad limit without a token
- **WHEN** `limit=0` is sent without a token
- **THEN** the answer is 401

#### Scenario: Pages
- **WHEN** a reader follows `next` with `limit=1` until it is absent
- **THEN** every living Capacity was given once

#### Scenario: Ended and requested again meanwhile
- **WHEN** a Capacity ends and another agent gets its name while a reader goes through the pages
- **THEN** the traversal has that id once, in its former or its new state

### Requirement: Readers leave the database to the agents
Two calls of readers at most SHALL use the database at once. Another one SHALL wait for its turn, and be answered 503 `unavailable` when it has none within the time that the database has to answer. A page SHALL read the latest request of each of its Capacities, and not those before.

#### Scenario: More readers than turns
- **WHEN** two calls of readers wait for the database and a third one is made
- **THEN** the third one is answered once one of them ended, or 503 `unavailable`, and an agent's inspection is answered meanwhile

### Requirement: Details of the catalog's answers
A query parameter that the catalog does not know SHALL be ignored, and of one given twice the first value SHALL count. A kind SHALL have its name, description, provisioner and `attachable`, always `true` or `false`. An answer 503 SHALL have no `Retry-After`. A call without a token SHALL be answered 401 also while the database does not answer.

#### Scenario: Unknown parameter
- **WHEN** a reader sends `GET /catalog/v1/capacities?kind=redis`
- **THEN** the answer is the first page of every kind

#### Scenario: Database down
- **WHEN** the database does not answer
- **THEN** a call with a token is answered 503 `unavailable`, and one without a token 401

### Requirement: What the catalog says of one Capacity
An entry of the catalog SHALL have the parameters, the phase and the reason that an inspection would give its owner, whatever version that owner negotiated, with the reasons of `2026-12-25`, and the time of the observation. A Capacity whose inspection in the latest version answers `not_found` SHALL NOT be listed. Until its first observation an entry SHALL have the phase `unknown`, the reason `not_observed` and no `observed_at`.

#### Scenario: Not observed yet
- **WHEN** the registry has a Capacity and no observation of it, as after `a2p registry import`
- **THEN** its entry has the phase `unknown`, the reason `not_observed`, and no `observed_at`

#### Scenario: Owner of a former version
- **WHEN** the owner of a `redis` has a profile that declares `2026-12-24` only
- **THEN** the catalog has the `redis`, which the owner's own list does not

#### Scenario: Same as its owner sees
- **WHEN** a reader lists the catalog and the owner of a Capacity inspects it at the same time in `2026-12-25`
- **THEN** both have the same parameters, phase and reason

### Requirement: Links of a Capacity in the catalog
A Capacity of the catalog SHALL have `depends_on`, the ids of the Capacities that its parameters name, an empty list when they name none, and `merge_request`, the address of the merge request of its latest request, absent while that request has none.

#### Scenario: What an attachment depends on
- **WHEN** an attachment names `redis.orders` and the namespace `team-a`
- **THEN** its `depends_on` is `["redis.orders", "namespace.team-a"]`

#### Scenario: Nothing named
- **WHEN** the catalog shows a namespace or a `redis`
- **THEN** its `depends_on` is `[]`

#### Scenario: Request not delivered yet
- **WHEN** the creation of a Capacity was accepted and has no merge request yet
- **THEN** the Capacity is in the catalog, not on `main`, without `merge_request`

### Requirement: The catalog is what was observed
An answer of the catalog SHALL come from the registry alone: no call to GitLab or Kubernetes is made for a reader. A phase whose observation is older than three minutes SHALL be `unknown`, as for an agent. No answer SHALL contain a value of a Secret, a token or an idempotency key.

#### Scenario: Upstream down
- **WHEN** GitLab and Kubernetes do not answer
- **THEN** the catalog answers, and the phases become `unknown` after three minutes

#### Scenario: References only
- **WHEN** the catalog shows an attachment
- **THEN** it has the namespace, the name and the keys of the Secret, and no value

### Requirement: A reader cannot write
The two paths of the catalog SHALL accept `GET` only, and every other method SHALL be answered with 405, before the token is looked at, and nothing recorded. Another path under `/catalog/v1/` SHALL be answered with 404, whatever the token. Every statement for a reader SHALL run in a transaction that PostgreSQL holds read-only. The authentication of a reader SHALL write nothing.

#### Scenario: Other method
- **WHEN** a reader sends `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE` to `/catalog/v1/capacities`
- **THEN** the answer is 405 with `Allow: GET`, with a token, with a wrong one and without one

#### Scenario: Statement that writes
- **WHEN** a statement that inserts, updates or deletes is run in the transaction of a reader's request
- **THEN** PostgreSQL refuses it

### Requirement: Readers and agents are apart
A reader's token SHALL be accepted under `/catalog/v1/` only, and SHALL be answered everywhere else like a token that does not exist. An agent's token SHALL be answered under `/catalog/v1/` like a token that does not exist. The catalog SHALL need no `UCP-Agent` header and SHALL NOT be a capability of the profile.

#### Scenario: Reader on the agents' operations
- **WHEN** a reader's token is sent to `GET /capacities`, `POST /capacities` or a release
- **THEN** the answer is 401, the same as for an unknown token, and nothing is recorded

#### Scenario: Agent on the catalog
- **WHEN** an agent's token is sent to `GET /catalog/v1/capacities`
- **THEN** the answer is 401 with `WWW-Authenticate: Bearer`, as the agents' operations answer

#### Scenario: Profile
- **WHEN** the profile at `/.well-known/ucp` is read
- **THEN** it does not name the catalog

### Requirement: Schema of the catalog
The answers of the catalog SHALL be valid against `docs/catalog/v1/catalog.json`, which SHALL allow no member it does not name. A member more SHALL need a new version, beside `v1`. An error SHALL be a JSON object with `code` and `content`, and its codes SHALL be `invalid_request` (400), `unauthorized` (401), `not_found` (404), `method_not_allowed` (405), `internal_error` (500) and `unavailable` (503).

#### Scenario: Samples
- **WHEN** the answers of the tests are validated against the schema
- **THEN** they are valid, the six errors included, and an answer with an unknown member is not
