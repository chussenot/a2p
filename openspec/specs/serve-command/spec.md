# serve-command Specification

## Purpose

The process behind `a2p serve`: how it is configured, how it reports its health and its work, and how it starts and stops.

## Requirements

### Requirement: Command
`a2p serve --config <file>` SHALL start the server and run until it is asked to stop. The existing commands SHALL behave as before. A usage error SHALL exit with 2, and a failure to start or to listen with 1, with one line on standard error that says why.

#### Scenario: Missing option
- **WHEN** `a2p serve` is run without `--config`
- **THEN** it prints the usage and exits with 2

#### Scenario: Existing command
- **WHEN** `a2p version` is run
- **THEN** it prints the version and exits with 0, as before

### Requirement: Health and readiness
`GET /healthz` SHALL answer 200 while the process serves. `GET /readyz` SHALL answer 200 when the database, GitLab and every cluster of the configuration accept the server's credentials, and 503 otherwise, naming the one that does not: the cluster of the server as `kubernetes`, another one as `kubernetes/` and its name. Neither needs authentication, and the result of a check SHALL be reused for 5 seconds.

#### Scenario: Database is down
- **WHEN** the database does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `database` as `unavailable`, and both answer 200 once it is back, without a restart

#### Scenario: GitLab is down
- **WHEN** GitLab does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `gitlab` as `unavailable`

#### Scenario: Another cluster is down
- **WHEN** a cluster that the configuration lists does not answer
- **THEN** `/readyz` answers 503 with that cluster as `unavailable` and `kubernetes` as `ok`, and `/servez` answers 200

### Requirement: Structured logs
The server SHALL write JSON lines to standard error. Each request SHALL produce one with the time, level, request id, method, route, status, duration and agent; a call of the catalog SHALL have the key `reader` with the reader's name, and no key `agent`. The request id SHALL be the `Request-Id` header when it is 1 to 128 letters, digits, `-`, `_` or `.`, and a new one otherwise, and SHALL be returned in the answer.

#### Scenario: Following a request
- **WHEN** an agent sends `Request-Id: abc-123`
- **THEN** the answer has the same header, and every log line of that request has that id

#### Scenario: Call of a reader
- **WHEN** a reader lists the catalog
- **THEN** the log line of the request has `reader` with the reader's name, no `agent` and no token

### Requirement: Bounded work
The server SHALL limit the time to read a header to 5 seconds, a request to 15, an answer to 60, an idle connection to 120, one upstream call to 10, and the work on one request to 45. When a request's time is up, the answer SHALL be 503.

#### Scenario: Slow client
- **WHEN** a client opens a connection and sends no header
- **THEN** the connection is closed after 5 seconds

#### Scenario: Slow upstream
- **WHEN** GitLab accepts a connection and does not answer
- **THEN** the agent gets 503 within 45 seconds

### Requirement: Graceful stop
On SIGTERM or SIGINT the server SHALL stop accepting connections, finish the requests under way for at most 50 seconds, and exit with 0. When it had to cut one off, it SHALL exit with 1.

#### Scenario: Stop during a request
- **WHEN** SIGTERM arrives while a merge request is being created
- **THEN** the agent gets its receipt before the process exits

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

### Requirement: Whether agents can be served
The server SHALL answer `GET /servez`, without authentication, with 200 while it can read and write its database, and with 503 otherwise or while it stops, whatever GitLab and Kubernetes do. The answer SHALL have no detail.

#### Scenario: GitLab away
- **WHEN** GitLab does not answer and the database does
- **THEN** `/servez` answers 200 and `/readyz` 503

#### Scenario: Database away
- **WHEN** the database does not answer
- **THEN** `/servez` answers 503
