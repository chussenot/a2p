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
