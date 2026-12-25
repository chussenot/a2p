# capacity-api Specification

## ADDED Requirements

### Requirement: A kind belongs to a version
Each kind SHALL belong to the version of the capability that introduced it: `namespace`, `gitlab-group` and `cache` to `2026-12-24`, `redis` and `attachment` to `2026-12-25`. To a client that negotiated a former version, a later kind SHALL NOT exist: it is not in the kinds, its Capacities are not in the list, and an operation that names it, in a body or in an id, SHALL be answered exactly as one that names a kind the server does not have.

#### Scenario: Former client lists
- **WHEN** an agent that has a `redis` and a namespace lists its Capacities with a client of `2026-12-24`
- **THEN** the list has the namespace only

#### Scenario: Former client names a later kind
- **WHEN** a client of `2026-12-24` requests a `redis`, or inspects, changes or releases `redis.orders`
- **THEN** the answer is the one it gets for the kind `nosuchkind`, byte for byte except the name

#### Scenario: Same agent, later client
- **WHEN** the same agent uses a client of `2026-12-25`
- **THEN** it sees the Capacities of every kind

### Requirement: Connection of a Capacity
In `2026-12-25`, a Capacity of an attachable kind SHALL have a member `connection` with the `host` and the `port` of the service inside the cluster, and an attachment SHALL have a member `connection` with `secret`: the `namespace`, the `name` and the `keys` of the Secret that holds its credential. A `connection` SHALL be made from the kind, the name and the parameters alone. No answer of the server, in any version, SHALL contain a value of a Secret.

#### Scenario: Service
- **WHEN** the owner inspects `redis.orders`
- **THEN** `connection` is `{"host": "redis.a2p-redis-orders.svc", "port": 6379}`

#### Scenario: Attachment
- **WHEN** the owner inspects the attachment `team-a-cache`
- **THEN** `connection.secret` has the namespace `a2p-ns-team-a`, the name `a2p-att-cache` and the keys `host`, `port`, `username`, `password`, `url` and `rotation`, and no value

#### Scenario: Other kinds
- **WHEN** the owner inspects a namespace or a cache
- **THEN** the Capacity has no `connection`

### Requirement: What a kind says in 2026-12-25
In `2026-12-25`, `GET /kinds` SHALL also give: for a parameter with listed values, `values`, those this agent may use; for a parameter that a change cannot change, `immutable` with the value `true`; and for a kind that an attachment can name, `attachable` with the value `true`.

#### Scenario: Plans of the agent
- **WHEN** an agent whose policy allows the plan `small` of `redis` lists the kinds with a client of `2026-12-25`
- **THEN** the parameter `plan` has the values `["small"]`, is `immutable`, and its description states the memory and the storage of each plan

#### Scenario: Former client
- **WHEN** the same agent lists the kinds with a client of `2026-12-24`
- **THEN** `redis` and `attachment` are not in the list, and no parameter has `values` or `immutable`

## MODIFIED Requirements

### Requirement: Operations
Under the endpoint its profile declares, the server SHALL offer: `GET /kinds`, `GET /capacities`, `POST /capacities`, `GET /capacities/{id}`, `GET /capacities/{id}/history`, `PUT /capacities/{id}` and `POST /capacities/{id}/release`. Another path SHALL be answered with 404 and another method on a known path with 405.

#### Scenario: Unknown method
- **WHEN** an agent sends `DELETE /capacities/namespace.team-a`
- **THEN** the answer is 405 with an `Allow` header, and nothing is written

#### Scenario: Client of the former operations
- **WHEN** a client validates the answers of the former operations against the schemas it had
- **THEN** they are valid: no answer has a field it does not know

#### Scenario: Client of the former version beside later kinds
- **WHEN** a client of `2026-12-24` uses every operation while the same agent has a `redis` and an attachment
- **THEN** every answer is valid against the schemas of `2026-12-24`

### Requirement: Change a Capacity
`PUT /capacities/{id}` with the complete `parameters` SHALL submit a change of a Capacity that is on `main`, and be answered like a request. A parameter that is missing SHALL be refused, not kept. A change of an immutable parameter SHALL be refused with `invalid_parameters` at that parameter.

#### Scenario: Accepted change
- **WHEN** the owner of a Capacity on `main` sends different valid parameters
- **THEN** the answer is 202 with a receipt whose action is `change`

#### Scenario: Nothing to change
- **WHEN** the parameters equal those on `main`
- **THEN** the outcome is `no_change` and nothing is written

#### Scenario: Immutable parameter
- **WHEN** the owner of an attachment sends a change with another `alias`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.alias` and nothing is written

### Requirement: Business outcomes
When the request was understood and cannot be satisfied, the answer SHALL be 200 with a UCP envelope whose status is `error` and messages with a type, a code, a content and a severity. The codes are `not_found`, `invalid_parameters`, `limit_exceeded`, `name_unavailable`, `change_in_progress`, `no_change`, `already_released`, `too_many_changes` and `capabilities_incompatible`, and in `2026-12-25` also `in_use`.

#### Scenario: Capacity that does not exist
- **WHEN** an agent inspects an id that no file and no merge request names
- **THEN** the answer is 200, the envelope's status is `error` and the code is `not_found`

#### Scenario: Correctable outcome
- **WHEN** the outcome is `invalid_parameters`, `limit_exceeded`, `no_change`, `change_in_progress`, `too_many_changes` or `in_use`
- **THEN** the severity is `recoverable`; for the others it is `unrecoverable`
