# capacity-api Specification

## ADDED Requirements

### Requirement: A kind belongs to a version
Each kind SHALL belong to the version of the capability that introduced it: `namespace`, `gitlab-group` and `cache` to `2026-12-24`, `redis`, `attachment` and each kind whose specification says so to `2026-12-25`. To an agent that negotiated a former version, a later kind SHALL NOT exist: it is not in the kinds, its Capacities are not in the list, and an operation that names it SHALL be answered as one that names a kind the server does not have, where such a kind is refused today.

#### Scenario: Former version lists
- **WHEN** an agent that has a `redis` and a namespace lists its Capacities while its profile declares `2026-12-24` only
- **THEN** the list has the namespace only

#### Scenario: Former version names a later kind
- **WHEN** an agent whose profile declares `2026-12-24` only requests a `redis`, or inspects, changes or releases `redis.orders`
- **THEN** the answer is the one it gets for the kind `nosuchkind`, byte for byte except the name

#### Scenario: Profile that declares the later version
- **WHEN** the profile of the same agent declares `2026-12-25` and the server has read it again
- **THEN** the agent sees the Capacities of every kind

### Requirement: Connection of a Capacity
In `2026-12-25`, the Capacity that an inspection returns SHALL have, for an attachable kind, a member `connection` with the `host` and the `port` of the service inside the cluster, and an attachment SHALL have a member `connection` with `secret`: the `namespace`, the `name` and the `keys` of the Secret that holds its credential. The list and the receipts SHALL NOT have one.

#### Scenario: Service
- **WHEN** the owner inspects `redis.orders`
- **THEN** `connection` is `{"host": "redis.a2p-redis-orders.svc", "port": 6379}`

#### Scenario: Attachment
- **WHEN** the owner inspects an attachment to a `redis` whose namespace is `team-a` and whose alias is `cache`
- **THEN** `connection.secret` has the namespace `a2p-ns-team-a`, the name `a2p-att-cache` and the keys `host`, `port`, `username`, `password`, `url` and `rotation`, and no value

### Requirement: A connection is a reference
A `connection` SHALL be made from the kind, the name and the parameters alone, without reading anything. Its schema SHALL give `keys` as a list of strings and name none, so that a later kind with other keys changes no schema. No answer of the server, in any version, SHALL contain a password, or an address that has one.

#### Scenario: Before the Capacity is ready
- **WHEN** the owner inspects an attachment that is `requested`
- **THEN** it has the same `connection` as when it is `ready`

#### Scenario: Other kinds
- **WHEN** the owner inspects a namespace or a cache
- **THEN** the Capacity has no `connection`

#### Scenario: List and receipt
- **WHEN** the owner lists its Capacities, or gets the receipt of a request for a `redis`
- **THEN** no entry and no receipt has a `connection`

### Requirement: What a kind says in 2026-12-25
In `2026-12-25`, `GET /kinds` SHALL also give: for a parameter with listed values, `values`, those this agent may use; for a parameter that a change cannot change, `immutable` with the value `true`; and for a kind that an attachment can name as its `service`, `attachable` with the value `true`. `immutable` and `attachable` SHALL be absent otherwise; `minimum` and `maximum` SHALL be given as in the former version.

#### Scenario: Plans of the agent
- **WHEN** an agent whose policy allows the plan `small` of `redis`, and whose profile declares `2026-12-25`, lists the kinds
- **THEN** `redis` is `attachable`, its parameter `plan` has the values `["small"]` and is `immutable`, and its description states the memory and the storage of each plan

#### Scenario: Former version
- **WHEN** the profile of the same agent declares `2026-12-24` only
- **THEN** `redis` and `attachment` are not in the list, and no kind or parameter has `values`, `immutable` or `attachable`

### Requirement: A refusal that the negotiated version cannot name
A refusal whose code the negotiated version does not have SHALL be answered 403 `forbidden`, with a content that says why and names no Capacity of a kind of a later version. The log SHALL have the code.

#### Scenario: In use, for a former client
- **WHEN** an agent whose profile declares `2026-12-24` only releases a namespace that one of its attachments names
- **THEN** the answer is 403 `forbidden`, its content says that attachments name the namespace and gives no id of them, and the log has `in_use`

## MODIFIED Requirements

### Requirement: Operations
Under the endpoint its profile declares, the server SHALL offer: `GET /kinds`, `GET /capacities`, `POST /capacities`, `GET /capacities/{id}`, `GET /capacities/{id}/history`, `PUT /capacities/{id}` and `POST /capacities/{id}/release`. Another path SHALL be answered with 404 and another method on a known path with 405.

#### Scenario: Unknown method
- **WHEN** an agent sends `DELETE /capacities/namespace.team-a`
- **THEN** the answer is 405 with an `Allow` header, and nothing is written

#### Scenario: Client of the former operations
- **WHEN** a client validates the answers of the former operations against the schemas it had
- **THEN** they are valid: no answer has a field it does not know

#### Scenario: Former version beside later kinds
- **WHEN** an agent whose profile declares `2026-12-24` only uses every operation while it has a `redis` and an attachment
- **THEN** every answer is valid against the schemas of `2026-12-24`

### Requirement: Kinds
`GET /kinds` SHALL list the kinds of the negotiated version that the calling agent may request, each with its description, its provisioner and its parameters: name, type, whether it is required, and the minimum and maximum that apply to this agent.

#### Scenario: Limits of the agent
- **WHEN** an agent whose policy allows at most 1000 millicores for `namespace` lists the kinds
- **THEN** the parameter `cpu_millicores` has the maximum 1000

#### Scenario: Kind not allowed
- **WHEN** an agent's policy does not name a kind
- **THEN** that kind is not in its list

#### Scenario: Kind of a later version
- **WHEN** an agent whose policy names `redis` lists the kinds while its profile declares `2026-12-24` only
- **THEN** `redis` is not in its list

### Requirement: List the agent's Capacities
`GET /capacities` SHALL list the Capacities of the calling agent, of the kinds of the negotiated version, that are on `main`, and those whose creation is open, each with its id, kind, name, parameters and whether it is on `main`. It SHALL NOT report a phase: that is what an inspection is for.

#### Scenario: Another agent's Capacity
- **WHEN** a Capacity belongs to another agent
- **THEN** it is not in the list

#### Scenario: Kind of a later version
- **WHEN** the agent has a `redis` and its profile declares `2026-12-24` only
- **THEN** the `redis` is not in the list

### Requirement: Change a Capacity
`PUT /capacities/{id}` with the complete `parameters` SHALL submit a change of a Capacity that is on `main`, and be answered like a request. A parameter that is missing SHALL be refused, not kept. A change of an immutable parameter SHALL be refused with `invalid_parameters` at that parameter, once the policy allowed the new value: the policy is checked first, as for every change.

#### Scenario: Accepted change
- **WHEN** the owner of a Capacity on `main` sends different valid parameters
- **THEN** the answer is 202 with a receipt whose action is `change`

#### Scenario: Nothing to change
- **WHEN** the parameters equal those on `main`
- **THEN** the outcome is `no_change` and nothing is written

#### Scenario: Immutable parameter
- **WHEN** the owner of an attachment sends a change with another `alias`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.alias` and nothing is written

#### Scenario: Immutable and not allowed
- **WHEN** an agent whose policy lists the plan `small` only sends a change of its `redis` to the plan `medium`
- **THEN** the outcome is `limit_exceeded`

### Requirement: Business outcomes
When the request was understood and cannot be satisfied, and the negotiated version has a code for it, the answer SHALL be 200 with a UCP envelope whose status is `error` and messages with a type, a code, a content and a severity. The codes are `not_found`, `invalid_parameters`, `limit_exceeded`, `name_unavailable`, `change_in_progress`, `no_change`, `already_released`, `too_many_changes` and `capabilities_incompatible`, and in `2026-12-25` also `in_use`.

#### Scenario: Capacity that does not exist
- **WHEN** an agent inspects an id that no file and no merge request names
- **THEN** the answer is 200, the envelope's status is `error` and the code is `not_found`

#### Scenario: Correctable outcome
- **WHEN** the outcome is `invalid_parameters`, `limit_exceeded`, `no_change`, `change_in_progress`, `too_many_changes` or `in_use`
- **THEN** the severity is `recoverable`; for the others it is `unrecoverable`
