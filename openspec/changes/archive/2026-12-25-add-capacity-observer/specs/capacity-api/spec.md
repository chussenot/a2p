# capacity-api Specification

## MODIFIED Requirements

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

### Requirement: Protocol errors
Any other failure SHALL use its HTTP status with a JSON object that has a `code` and a `content`: 400 `invalid_request`, 401 `unauthorized`, 403 `forbidden`, 409 `idempotency_key_reused`, 500 `internal_error`, 502 `upstream_refused`, 503 `upstream_unavailable` or `outcome_unknown`, those of `ucp-discovery`, and those the design gives for 404, 405, 413 and 415. No answer SHALL contain a credential or the body of an upstream error.

#### Scenario: GitLab does not answer a read
- **WHEN** GitLab cannot be reached, times out or answers with a 5xx while the server checks a write that it has not recorded
- **THEN** the answer is 503 `upstream_unavailable` with a `Retry-After` header

#### Scenario: GitLab refuses the server
- **WHEN** GitLab answers the server's own credential with 401 or 403 while a request is checked
- **THEN** the answer is 502 `upstream_refused`, and the log names the operation that was refused; for a request that was recorded already it is 503 `outcome_unknown`
