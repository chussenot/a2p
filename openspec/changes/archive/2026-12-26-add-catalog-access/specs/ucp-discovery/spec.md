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

### Requirement: Authority of the declared schemas
The service and each version of the capability SHALL declare their `schema` and `spec` under `https://chussenot.github.io/a2p/`, whose reversed host is the prefix of their names. The files SHALL be in this repository, one directory per version, where the documentation site publishes them. Every answer to an operation of the capability SHALL be valid against the files of the version that was negotiated, and the files of a version SHALL NOT change once it was released.

#### Scenario: Authority binding
- **WHEN** the derivation algorithm of UCP is applied to the declared schema addresses
- **THEN** the binding is valid for the service and for each version of the capability

#### Scenario: Pages not enabled yet
- **WHEN** the documentation site is not published
- **THEN** the server works and is tested against the files of the repository, and the documentation says that the addresses do not answer yet

#### Scenario: Former version untouched
- **WHEN** the files of `docs/ucp/2026-12-24/` are compared with those of the commit that released that version
- **THEN** they are the same, byte for byte
