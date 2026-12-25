# agent-registry Specification

## Purpose

The agents that may use a2p, as durable records: who each one is and who answers for it, what it may ask for, how it proves its identity, and who may change any of this.

## ADDED Requirements

### Requirement: Stable identity
Each agent SHALL have an id that is made at its creation and never changes or is used again. Its name, owner, description and profile can change and SHALL be recorded apart from the id. Name and profile SHALL be unique. A name SHALL NOT begin like an id.

#### Scenario: Created
- **WHEN** an administrator creates an agent with a name, an owner, a profile and a policy
- **THEN** it is `active`, has an id, and the record says who created it and when

#### Scenario: Name in use
- **WHEN** the name or the profile belongs to another agent, whatever its state
- **THEN** the command exits with 1 and nothing is recorded

### Requirement: Tokens are shown once
A token SHALL have 256 random bits. It SHALL be printed once, alone on standard output, when it is made. Only its SHA-256 digest SHALL be kept. No command, answer, log line, event or column SHALL contain it.

#### Scenario: Search after creation
- **WHEN** an agent was created, used and rotated, and every table, log and answer is searched
- **THEN** no token is found, and the stored digest is that of the token printed

### Requirement: Rotation keeps the agent
`rotate-token` SHALL give the agent a new token and end the former ones, at once or after an overlap that the administrator gives, of at most 7 days. The id, the policy and the Capacities SHALL NOT change.

#### Scenario: Without an overlap
- **WHEN** the token is rotated
- **THEN** the next request with the former token is answered 401, and one with the new token is served

#### Scenario: With an overlap
- **WHEN** the token is rotated with an overlap of one hour
- **THEN** both tokens work until then, and only the new one afterwards

### Requirement: Suspension and revocation take effect at once
A change of an agent's state or credentials SHALL count from the next request on every server. A suspended agent SHALL be able to be reactivated with the same tokens. A revoked one SHALL NOT, and all its credentials SHALL end. Neither SHALL change its Capacities or its history.

#### Scenario: Suspended
- **WHEN** an active agent is suspended
- **THEN** each of its operations is answered 403 `forbidden`, and after its reactivation they are served again

#### Scenario: Revoked
- **WHEN** an agent is revoked
- **THEN** its tokens are answered 401, reactivating it exits with 1, and its record can still be inspected

#### Scenario: One credential withdrawn
- **WHEN** one of two valid credentials is revoked
- **THEN** only the other works

### Requirement: Policies have versions
A policy SHALL state the kinds an agent may request, their limits and the number of open changes. A change SHALL add a version and keep the former ones. A policy with an unknown kind, parameter or field SHALL be refused. An agent SHALL have no way to change a policy, its own included.

#### Scenario: Limit lowered
- **WHEN** an administrator lowers a limit while the server runs
- **THEN** the next request above it has the outcome `limit_exceeded`, and both versions can be read

#### Scenario: Typing error
- **WHEN** the policy limits `cpu_milicores`
- **THEN** the command exits with 1, names the parameter, and the version in force stays

#### Scenario: Server's role
- **WHEN** the server's database role is used to change an agent, a credential's end or a policy
- **THEN** PostgreSQL refuses

### Requirement: Only administrators manage agents
Agents SHALL be managed only by the command line, with the database identity of an administrator, whose name SHALL be recorded as PostgreSQL gives it. The server SHALL have no operation for it.

#### Scenario: With the server's connection
- **WHEN** `a2p agent create` is run with the server's connection string
- **THEN** it exits with 1 and nothing is recorded

#### Scenario: Over HTTP
- **WHEN** an agent looks for an administrative path under any prefix of the server
- **THEN** the answer is 404

### Requirement: Agents of the former configuration are taken over
`a2p agent import --config <file>` SHALL record each agent of a former configuration with its name, digest, profile and limits, so that its token keeps working. Running it again SHALL change nothing. It SHALL record all or none.

#### Scenario: Upgrade
- **WHEN** a configuration with two agents is imported and the server is restarted without them in its file
- **THEN** both tokens work with the same limits
