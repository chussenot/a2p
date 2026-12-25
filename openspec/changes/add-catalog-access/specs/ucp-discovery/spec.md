# ucp-discovery Specification

## MODIFIED Requirements

### Requirement: The platform advertises its profile
Every operation of the capability on Capacity SHALL require a `UCP-Agent` header that is an RFC 8941 dictionary with a string member `profile`. When it is missing, malformed, not an `https` address, or its host does not resolve, the answer SHALL be 400 `invalid_profile_url`. The catalog of `catalog-access` is not an operation of the capability: it SHALL need no such header and SHALL have no envelope.

#### Scenario: Missing header
- **WHEN** an authenticated agent sends no `UCP-Agent`
- **THEN** the answer is 400 `invalid_profile_url`

#### Scenario: Reader without the header
- **WHEN** a reader lists the catalog without a `UCP-Agent` header
- **THEN** the answer is 200, and it has no member `ucp`

### Requirement: Envelope
Every answer with the status 200 or 202 to an operation of the capability on Capacity SHALL have a member `ucp` with the version `2026-08-25`, the status `success` or `error`, and the negotiated capability with its version, or no capability when none is common.

#### Scenario: Accepted request
- **WHEN** a request is accepted
- **THEN** `ucp.status` is `success` and `ucp.capabilities` has only `io.github.chussenot.platform.capacity`
