# capacity-api

## ADDED Requirements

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

## MODIFIED Requirements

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

### Requirement: Inspect a Capacity
`GET /capacities/{id}` SHALL return the Capacity as last observed (`capacity-observation`): id, kind, name, owner, parameters, phase, reason, conditions, latest change, `observed_at`, the time of its evidence, and before `2027-01-01` provisioner and resources. The latest change SHALL be the latest request that has a merge request, as the registry knows it.

#### Scenario: Parameters shown
- **WHEN** a Capacity is on `main` and a change of its parameters is open or was rejected, whether or not it was observed since
- **THEN** the parameters are those of `main`

#### Scenario: Not yet on main
- **WHEN** a Capacity is `requested`, `rejected` or `released`
- **THEN** the parameters are those of its latest merge request that states some

### Requirement: Business outcomes
When the request was understood and cannot be satisfied, and the negotiated version has a code for it, the answer SHALL be 200 with a UCP envelope whose status is `error` and messages with a type, a code, a content and a severity. The codes are `not_found`, `invalid_parameters`, `limit_exceeded`, `name_unavailable`, `change_in_progress`, `no_change`, `already_released`, `too_many_changes` and `capabilities_incompatible`, and from `2026-12-25` on also `in_use`.

#### Scenario: Capacity that does not exist
- **WHEN** an agent inspects an id that no file and no merge request names
- **THEN** the answer is 200, the envelope's status is `error` and the code is `not_found`

#### Scenario: Correctable outcome
- **WHEN** the outcome is `invalid_parameters`, `limit_exceeded`, `no_change`, `change_in_progress`, `too_many_changes` or `in_use`
- **THEN** the severity is `recoverable`; for the others it is `unrecoverable`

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
