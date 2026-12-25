# serve-command Specification

## MODIFIED Requirements

### Requirement: Health and readiness
`GET /healthz` SHALL answer 200 while the process serves. `GET /readyz` SHALL answer 200 when the database, GitLab and Kubernetes accept the server's credentials, and 503 otherwise, naming the one that does not. Neither needs authentication, and the result of a check SHALL be reused for 5 seconds.

#### Scenario: Database is down
- **WHEN** the database does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `database` as `unavailable`, and both answer 200 once it is back, without a restart

#### Scenario: GitLab is down
- **WHEN** GitLab does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `gitlab` as `unavailable`

## REMOVED Requirements

### Requirement: No state of its own
**Reason**: Identities, policies, requests and history must survive the server and be shared by several.
**Migration**: The state is in the database (`State in the database`); a server can still be stopped, replaced or doubled at any time.

### Requirement: Configuration
**Reason**: Agents and policies left the configuration.
**Migration**: `Configuration file`, in this change.

## ADDED Requirements

### Requirement: State in the database
The server SHALL keep its lasting state in the database only. What it holds in memory SHALL be copies that can be read again. It SHALL NOT start without the database, nor answer an operation from memory while the database does not answer.

#### Scenario: Database missing at the start
- **WHEN** the database cannot be reached or its schema is older than the server
- **THEN** the server exits with 1 and says which of the two

#### Scenario: Restart between a request and its replay
- **WHEN** the server is restarted after it accepted a request, and the agent repeats the request with the same key
- **THEN** the answer is the same receipt

#### Scenario: Second server
- **WHEN** two servers use one database
- **THEN** an agent gets the same answers from both

### Requirement: Configuration file
The configuration SHALL be one JSON file with the fields of the design's example. An unknown field, a missing one that the design does not call optional, or a former field SHALL prevent the start. Agents and policies SHALL NOT be in it.

#### Scenario: Agents in the file
- **WHEN** the configuration still has `agents`
- **THEN** the server exits with 1 and names `a2p agent import`

#### Scenario: Unreadable token file
- **WHEN** a token file does not exist or is empty at the start
- **THEN** the server exits with 1 and names the file
