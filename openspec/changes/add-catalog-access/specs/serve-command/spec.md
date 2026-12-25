# serve-command Specification

## MODIFIED Requirements

### Requirement: Structured logs
The server SHALL write JSON lines to standard error. Each request SHALL produce one with the time, level, request id, method, route, status, duration and agent, or the reader in the place of the agent for a call of the catalog. The request id SHALL be the `Request-Id` header when it is 1 to 128 letters, digits, `-`, `_` or `.`, and a new one otherwise, and SHALL be returned in the answer.

#### Scenario: Following a request
- **WHEN** an agent sends `Request-Id: abc-123`
- **THEN** the answer has the same header, and every log line of that request has that id

#### Scenario: Call of a reader
- **WHEN** a reader lists the catalog
- **THEN** the log line of the request has the reader's id and no token
