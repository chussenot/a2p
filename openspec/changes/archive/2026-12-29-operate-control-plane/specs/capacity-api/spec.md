# capacity-api

## MODIFIED Requirements

### Requirement: Protocol errors
Any other failure SHALL use its HTTP status with a JSON object that has a `code` and a `content`: 400 `invalid_request`, 401 `unauthorized`, 403 `forbidden`, 409 `idempotency_key_reused`, 500 `internal_error`, 502 `upstream_refused`, 503 `upstream_unavailable` or `outcome_unknown`, those of `ucp-discovery`, and those the design gives for 404, 405, 413 and 415. No answer SHALL contain a credential or the body of an upstream error.

#### Scenario: GitLab does not answer a read
- **WHEN** GitLab cannot be reached, times out or answers with a 5xx while the server checks a write that it has not recorded
- **THEN** the answer is 503 `upstream_unavailable` with a `Retry-After` header

#### Scenario: GitLab refuses the server
- **WHEN** GitLab answers the server's own credential with 401 or 403 while a request is checked
- **THEN** the answer is 502 `upstream_refused` with a `Retry-After` header, and the log names the operation that was refused; for a request that was recorded already it is 503 `outcome_unknown`
