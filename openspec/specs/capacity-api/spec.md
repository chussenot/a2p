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

### Requirement: Kinds
`GET /kinds` SHALL list the kinds the calling agent may request, each with its description, its provisioner and its parameters: name, type, whether it is required, and the minimum and maximum that apply to this agent.

#### Scenario: Limits of the agent
- **WHEN** an agent whose policy allows at most 1000 millicores for `namespace` lists the kinds
- **THEN** the parameter `cpu_millicores` has the maximum 1000

#### Scenario: Kind not allowed
- **WHEN** an agent's policy does not name a kind
- **THEN** that kind is not in its list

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
`GET /capacities/{id}` SHALL return the Capacity as last observed (`capacity-observation`): id, kind, name, owner, provisioner, parameters, phase, reason, conditions, resources, latest change and `observed_at`, the time of the observation. The latest change SHALL be the latest request that has a merge request, as the registry knows it.

#### Scenario: Parameters shown
- **WHEN** a Capacity is on `main` and a change of its parameters is open or was rejected, whether or not it was observed since
- **THEN** the parameters are those of `main`

#### Scenario: Not yet on main
- **WHEN** a Capacity is `requested`, `rejected` or `released`
- **THEN** the parameters are those of its latest merge request that states some

### Requirement: List the agent's Capacities
`GET /capacities` SHALL list the Capacities of the calling agent that are on `main`, and those whose creation is open, each with its id, kind, name, parameters and whether it is on `main`. It SHALL NOT report a phase: that is what an inspection is for.

#### Scenario: Another agent's Capacity
- **WHEN** a Capacity belongs to another agent
- **THEN** it is not in the list

### Requirement: Change a Capacity
`PUT /capacities/{id}` with the complete `parameters` SHALL submit a change of a Capacity that is on `main`, and be answered like a request. A parameter that is missing SHALL be refused, not kept.

#### Scenario: Accepted change
- **WHEN** the owner of a Capacity on `main` sends different valid parameters
- **THEN** the answer is 202 with a receipt whose action is `change`

#### Scenario: Nothing to change
- **WHEN** the parameters equal those on `main`
- **THEN** the outcome is `no_change` and nothing is written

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
When the request was understood and cannot be satisfied, the answer SHALL be 200 with a UCP envelope whose status is `error` and messages with a type, a code, a content and a severity. The codes are `not_found`, `invalid_parameters`, `limit_exceeded`, `name_unavailable`, `change_in_progress`, `no_change`, `already_released`, `too_many_changes` and `capabilities_incompatible`.

#### Scenario: Capacity that does not exist
- **WHEN** an agent inspects an id that no file and no merge request names
- **THEN** the answer is 200, the envelope's status is `error` and the code is `not_found`

#### Scenario: Correctable outcome
- **WHEN** the outcome is `invalid_parameters`, `limit_exceeded`, `no_change`, `change_in_progress` or `too_many_changes`
- **THEN** the severity is `recoverable`; for the others it is `unrecoverable`

### Requirement: Protocol errors
Any other failure SHALL use its HTTP status with a JSON object that has a `code` and a `content`: 400 `invalid_request`, 401 `unauthorized`, 403 `forbidden`, 409 `idempotency_key_reused`, 500 `internal_error`, 502 `upstream_refused`, 503 `upstream_unavailable` or `outcome_unknown`, those of `ucp-discovery`, and those the design gives for 404, 405, 413 and 415. No answer SHALL contain a credential or the body of an upstream error.

#### Scenario: GitLab does not answer a read
- **WHEN** GitLab cannot be reached, times out or answers with a 5xx while the server checks a write that it has not recorded
- **THEN** the answer is 503 `upstream_unavailable` with a `Retry-After` header

#### Scenario: GitLab refuses the server
- **WHEN** GitLab answers the server's own credential with 401 or 403 while a request is checked
- **THEN** the answer is 502 `upstream_refused`, and the log names the operation that was refused; for a request that was recorded already it is 503 `outcome_unknown`
