# catalog-access Specification

## ADDED Requirements

### Requirement: Readers
A reader SHALL be a caller that is neither an agent nor an administrator, with an id that never changes, a unique name, and no policy, profile or Capacity. Only an administrator SHALL make, list, rotate or revoke readers, with `a2p reader`, and each of these acts SHALL be an event. A reader's token SHALL follow the rules of an agent's token: 256 random bits, printed once, kept as a digest.

#### Scenario: Created
- **WHEN** an administrator runs `a2p reader create --name backstage`
- **THEN** the token is printed once, alone on standard output, and an event says who created the reader

#### Scenario: Revoked
- **WHEN** an administrator revokes a reader
- **THEN** its next call is answered with 401

#### Scenario: Search after use
- **WHEN** a reader was created, used and rotated, and every table, log and answer is searched
- **THEN** no token is found

### Requirement: The catalog lists every living Capacity
`GET /catalog/v1/capacities` SHALL give a reader the living Capacities of every agent, in pages of at most 500, each with its id, kind, name, owner, provisioner, parameters, phase, reason, time of observation, whether it is on `main`, its `connection` when it has one, the ids of the Capacities it depends on, and the address of its latest merge request. `GET /catalog/v1/kinds` SHALL give the kinds with their descriptions.

#### Scenario: Capacities of two agents
- **WHEN** two agents each have a namespace and a reader lists the catalog
- **THEN** both are in the list, each with the id and the name of its owner

#### Scenario: What an attachment depends on
- **WHEN** an attachment names `redis.orders` and the namespace `team-a`
- **THEN** its `depends_on` is `["redis.orders", "namespace.team-a"]`

#### Scenario: Pages
- **WHEN** a reader follows `next` with `limit=1` until it is absent
- **THEN** every living Capacity was given once

#### Scenario: Ended Capacity
- **WHEN** a Capacity was observed `released`, or its creation was rejected
- **THEN** it is not in the catalog

### Requirement: The catalog is what was observed
An answer of the catalog SHALL come from the registry alone: no call to GitLab or Kubernetes is made for a reader. A phase whose observation is older than three minutes SHALL be `unknown`, as for an agent. No answer SHALL contain a value of a Secret, a token or an idempotency key.

#### Scenario: Upstream down
- **WHEN** GitLab and Kubernetes do not answer
- **THEN** the catalog answers, and the phases become `unknown` after three minutes

#### Scenario: References only
- **WHEN** the catalog shows an attachment
- **THEN** it has the namespace, the name and the keys of the Secret, and no value

### Requirement: A reader cannot write
The paths under `/catalog/v1/` SHALL accept `GET` only, and every other method SHALL be answered with 405 and nothing recorded. Every statement for a reader SHALL run in a transaction that PostgreSQL holds read-only. The authentication of a reader SHALL write nothing.

#### Scenario: Other method
- **WHEN** a reader sends `POST`, `PUT`, `PATCH` or `DELETE` to `/catalog/v1/capacities`
- **THEN** the answer is 405 with `Allow: GET`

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
- **THEN** the answer is 401

#### Scenario: Profile
- **WHEN** the profile at `/.well-known/ucp` is read
- **THEN** it does not name the catalog

### Requirement: Schema of the catalog
The answers of the catalog SHALL be valid against `docs/catalog/v1/catalog.json`, which SHALL allow no member it does not name. A member more SHALL need a new version, beside `v1`.

#### Scenario: Samples
- **WHEN** the answers of the tests are validated against the schema
- **THEN** they are valid, and an answer with an unknown member is not
