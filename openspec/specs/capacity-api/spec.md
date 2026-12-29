# capacity-api Specification

## Purpose

The REST operations through which an agent works with Capacity, their payloads and their errors, the same for every kind and every provisioning mechanism.

## Requirements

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
`GET /kinds` SHALL list the kinds of the negotiated version that the calling agent may request, each with its description, before `2027-01-01` its provisioner, and its parameters: name, type, whether it is required, and the minimum and maximum that apply to this agent.

#### Scenario: Limits of the agent
- **WHEN** an agent whose policy allows at most 1000 millicores for `namespace` lists the kinds
- **THEN** the parameter `cpu_millicores` has the maximum 1000

#### Scenario: Kind not allowed
- **WHEN** an agent's policy does not name a kind
- **THEN** that kind is not in its list

#### Scenario: Kind of a later version
- **WHEN** an agent whose policy names `redis` lists the kinds while its profile declares `2026-12-24` only
- **THEN** `redis` is not in its list

### Requirement: Request a Capacity
`POST /capacities` with `kind`, `name` and `parameters` SHALL submit the creation of a Capacity, and `202 Accepted` SHALL be its answer once the merge request exists, with a receipt and the `Location` of the Capacity. The receipt SHALL say that nothing is provisioned yet.

#### Scenario: Accepted request
- **WHEN** an authorised agent requests an allowed kind with valid parameters and a free name
- **THEN** the answer is 202 with a receipt that has the id, the action `create`, the parameters and the number and address of the merge request

#### Scenario: Name in use
- **WHEN** the Capacity's file is already on `main`, whoever owns it, or another agent has an open creation of it
- **THEN** the outcome is `name_unavailable` and nothing is written

#### Scenario: Name whose resources still exist
- **WHEN** the file is not on `main` and a resource of that name still exists, or the release was not executed yet
- **THEN** the outcome is `name_unavailable` and nothing is written

#### Scenario: Resources cannot be read
- **WHEN** Kubernetes does not answer while the name is checked
- **THEN** the answer is 503 `upstream_unavailable` and nothing is written

### Requirement: Inspect a Capacity
`GET /capacities/{id}` SHALL return the Capacity as last observed (`capacity-observation`): id, kind, name, owner, parameters, phase, reason, conditions, latest change, `observed_at`, the time of its evidence, and before `2027-01-01` provisioner and resources. The latest change SHALL be the latest request that has a merge request, as the registry knows it.

#### Scenario: Parameters shown
- **WHEN** a Capacity is on `main` and a change of its parameters is open or was rejected, whether or not it was observed since
- **THEN** the parameters are those of `main`

#### Scenario: Not yet on main
- **WHEN** a Capacity is `requested`, `rejected` or `released`
- **THEN** the parameters are those of its latest merge request that states some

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

### Requirement: Release a Capacity
`POST /capacities/{id}/release` SHALL submit the removal of a Capacity that is on `main`, and be answered like a request. Its body SHALL be empty or an empty object.

#### Scenario: Accepted release
- **WHEN** the owner of a Capacity on `main` releases it
- **THEN** the answer is 202 with a receipt whose action is `release`

#### Scenario: Already released
- **WHEN** the owner changes or releases a Capacity whose file is not on `main` and whose latest merge request is not a creation that is open or closed
- **THEN** the outcome is `already_released` and nothing is written

#### Scenario: Never on main
- **WHEN** an agent changes or releases a Capacity whose file is not on `main` and whose latest merge request is its own creation, not merged
- **THEN** the outcome is `change_in_progress` while that creation is open and `not_found` once it is closed

### Requirement: Strict input
A body SHALL be one JSON object of at most 64 KiB with the content type `application/json`; the empty body of a release needs none. A field the operation does not define, a wrong type, a number that is not whole, and a value out of range SHALL be refused, and the message SHALL name the field with a JSONPath.

#### Scenario: Unknown field
- **WHEN** a request has the parameter `cpu` instead of `cpu_millicores`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.cpu`

#### Scenario: Not JSON
- **WHEN** the body is not valid JSON
- **THEN** the answer is 400 with the code `invalid_request`

#### Scenario: Wrong content type or too large
- **WHEN** the content type is `text/plain`, or the body is larger than 64 KiB
- **THEN** the answer is 415, or 413, and nothing is written

### Requirement: Business outcomes
When the request was understood and cannot be satisfied, and the negotiated version has a code for it, the answer SHALL be 200 with a UCP envelope whose status is `error` and messages with a type, a code, a content and a severity. The codes are `not_found`, `invalid_parameters`, `limit_exceeded`, `name_unavailable`, `change_in_progress`, `no_change`, `already_released`, `too_many_changes` and `capabilities_incompatible`, and from `2026-12-25` on also `in_use`.

#### Scenario: Capacity that does not exist
- **WHEN** an agent inspects an id that no file and no merge request names
- **THEN** the answer is 200, the envelope's status is `error` and the code is `not_found`

#### Scenario: Correctable outcome
- **WHEN** the outcome is `invalid_parameters`, `limit_exceeded`, `no_change`, `change_in_progress`, `too_many_changes` or `in_use`
- **THEN** the severity is `recoverable`; for the others it is `unrecoverable`

### Requirement: Protocol errors
Any other failure SHALL use its HTTP status with a JSON object that has a `code` and a `content`: 400 `invalid_request`, 401 `unauthorized`, 403 `forbidden`, 409 `idempotency_key_reused`, 500 `internal_error`, 502 `upstream_refused`, 503 `upstream_unavailable` or `outcome_unknown`, those of `ucp-discovery`, and those the design gives for 404, 405, 413 and 415. No answer SHALL contain a credential or the body of an upstream error.

#### Scenario: GitLab does not answer a read
- **WHEN** GitLab cannot be reached, times out or answers with a 5xx while the server checks a write that it has not recorded
- **THEN** the answer is 503 `upstream_unavailable` with a `Retry-After` header

#### Scenario: GitLab refuses the server
- **WHEN** GitLab answers the server's own credential with 401 or 403 while a request is checked
- **THEN** the answer is 502 `upstream_refused` with a `Retry-After` header, and the log names the operation that was refused; for a request that was recorded already it is 503 `outcome_unknown`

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
A `connection` SHALL be made from what was recorded when the Capacity was accepted, which is its kind, name, parameters, id and placement, without reading anything. Its schema SHALL give `keys` as a list of strings and name none, so that a later kind with other keys changes no schema. No answer of the server, in any version, SHALL contain a password, or an address that has one.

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

### Requirement: No engine in 2027-01-01
In `2027-01-01`, no member of an answer SHALL name an engine, a module, a placement, a cloud account or an object of Kubernetes, but for the Secret of an attachment: a kind and a Capacity have no `provisioner`, neither a condition nor an event has a `source`, neither a Capacity nor an event has `resources`, and an execution in the history is an `id`, with its begin and its end once they are known, whatever the engine. A message or a description, which is for people, MAY name a system.

#### Scenario: Execution of any engine
- **WHEN** the owner reads in `2027-01-01` the history of a Capacity that Argo CD made, and of one that a pipeline made
- **THEN** the request of each has an `execution` with an `id`, and with `began_at` and `ended_at` once its engine told them

#### Scenario: Event with resources alone
- **WHEN** an observation found another state of a resource and nothing else, and the history is read in `2027-01-01`
- **THEN** its event is left out, as it would say nothing, and `next` is as in the former versions

### Requirement: One state in every version
Phases, conditions and outcomes SHALL be the same in every version. So SHALL the reasons, but for those that name a system: in `2027-01-01`, `kubernetes_unavailable` is `provider_unavailable`, and `gitlab_refused` is `change_refused`. What another requirement says of `2026-12-25` SHALL hold in `2027-01-01` too, unless one says otherwise.

#### Scenario: Three clients
- **WHEN** three agents whose profiles declare one version each inspect Capacities of the same kind and state
- **THEN** each answer is valid against its version, the phases and reasons are the same, and the one of `2027-01-01` has no `provisioner`, `source` or `resources`

#### Scenario: Provider that does not answer
- **WHEN** the Kubernetes API does not answer, and three agents whose profiles declare one version each inspect a Capacity
- **THEN** the phase is `unknown` for each, with the reason `kubernetes_unavailable` in the two former versions and `provider_unavailable` in `2027-01-01`, there, in its condition and in its history

#### Scenario: Request that GitLab refused for good
- **WHEN** a request was given up because GitLab refused it, and its history is read in `2026-12-25` and in `2027-01-01`
- **THEN** the reason of the request and of its event is `gitlab_refused` in the first and `change_refused` in the second

#### Scenario: Former versions
- **WHEN** the operations are used in `2026-12-24` and `2026-12-25` as before this version existed
- **THEN** the answers have the same members and values

### Requirement: Plans are described
In `2027-01-01`, the parameter `plan` of a kind SHALL have, for each value the agent may use, a description of what it promises, and the region and the residency of its data when its placement has them. They SHALL be those of the placement that a request of this agent would get now. What other requirements ask of the description of `plan` SHALL be in the descriptions of the plans and of the kind.

#### Scenario: Two agents, two regions
- **WHEN** an offering has two placements and the policies of two agents allow one each
- **THEN** each agent sees the region of its own, and nothing of the other

### Requirement: One form for a connection
In `2027-01-01`, a `connection` SHALL have an `interface`, and `attributes` with strings and whole numbers, or for an attachment the reference `secret`. The description of a kind whose connection has attributes SHALL name them and the interface; that of an attachment is the interface of its service. A kind SHALL say with `connects_by` whether it is used through an `attachment` or through `access`, or have no such member. There SHALL be no credential in a connection.

#### Scenario: Service
- **WHEN** the owner inspects `redis.orders`
- **THEN** `connection` is `{"interface": "redis", "attributes": {"host": "redis.a2p-redis-orders.svc", "port": 6379}}`

#### Scenario: Description and connection agree
- **WHEN** a Capacity of each kind that has a connection is inspected
- **THEN** its attributes are those that the description of the kind names, no more and no less

### Requirement: A later kind needs no version
A kind that is added after `2027-01-01` SHALL belong to that version, as long as its forms can say what the kind needs. The schemas of `2027-01-01` SHALL say that kinds, interfaces, attributes and reasons can be added. To an agent that negotiated a former version, such a kind SHALL NOT exist, as "A kind belongs to a version" says.

#### Scenario: Kind added later
- **WHEN** a kind with another interface is added to the server
- **THEN** agents of `2027-01-01` get it in their lists, the files of that version are unchanged, and agents of `2026-12-25` do not see it
