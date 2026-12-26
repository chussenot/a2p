# ucp-discovery Specification

## MODIFIED Requirements

### Requirement: Business profile
`GET /.well-known/ucp` SHALL answer, without authentication, with a business profile that is valid against the official schema of UCP 2026-08-25. It SHALL declare the version `2026-08-25`, one service `io.github.chussenot.platform` with the transport `rest`, one capability `io.github.chussenot.platform.capacity`, each with one entry for each version the server has, `2026-12-24` and `2026-12-25`, and an empty `payment_handlers`. The entries of the service SHALL have the same endpoint.

#### Scenario: Discovery
- **WHEN** a client requests `/.well-known/ucp`
- **THEN** the answer is 200 with `application/json`, and the official schema `profile.json#/$defs/business_schema` accepts it

#### Scenario: What is not claimed
- **WHEN** the profile is read
- **THEN** it declares no `dev.ucp.*` service or capability, no other transport, no `supported_versions` and no signing key

#### Scenario: Two versions
- **WHEN** the profile is read
- **THEN** the service and the capability have two entries each, every entry names the schema of its own version, all name the one page of the specification, which says what came with each version, and the two entries of the service have one endpoint

### Requirement: Authority of the declared schemas
The service and each version of the capability SHALL declare their `schema` and `spec` under `https://chussenot.github.io/a2p/`, whose reversed host is the prefix of their names. The files SHALL be in this repository, one directory per version, where the documentation site publishes them. Every answer of the server SHALL be valid against the files of the version that was negotiated, and the files of a version SHALL NOT change once it was released.

#### Scenario: Authority binding
- **WHEN** the derivation algorithm of UCP is applied to the declared schema addresses
- **THEN** the binding is valid for the service and for each version of the capability

#### Scenario: Pages not enabled yet
- **WHEN** the documentation site is not published
- **THEN** the server works and is tested against the files of the repository, and the documentation says that the addresses do not answer yet

#### Scenario: Former version untouched
- **WHEN** the files of `docs/ucp/2026-12-24/` are compared with those of the commit that released that version
- **THEN** they are the same, byte for byte

### Requirement: Version and capability negotiation
The server SHALL compare exact versions. When the platform's `ucp.version` is not `2026-08-25`, the answer SHALL be 422 `version_unsupported`. When the platform does not declare the capability `io.github.chussenot.platform.capacity` in a version the server has, the outcome SHALL be `capabilities_incompatible`. When it declares several, the latest one that the server has SHALL be negotiated, from the profile as this server last read it, and the whole answer SHALL follow it.

#### Scenario: Other protocol version
- **WHEN** the platform's profile declares `2026-04-08`
- **THEN** the answer is 422 `version_unsupported`, which names the supported version

#### Scenario: No common capability
- **WHEN** the platform's profile declares only `dev.ucp.shopping.checkout`
- **THEN** the answer is 200 with the status `error`, empty `capabilities` and the code `capabilities_incompatible`

#### Scenario: Former version
- **WHEN** the platform's profile declares the capability in `2026-12-24` only
- **THEN** the envelope names `2026-12-24`, and the answer is valid against the schemas of that version

#### Scenario: Both versions
- **WHEN** the platform's profile declares the capability in `2026-12-24` and in `2026-12-25`
- **THEN** the envelope names `2026-12-25`

#### Scenario: Version the server does not have
- **WHEN** the platform's profile declares the capability in `2027-06-01` only
- **THEN** the outcome is `capabilities_incompatible`

#### Scenario: Profile changed a moment ago
- **WHEN** an agent's profile went from `2026-12-24` to both versions, and one of two servers still has the former one cached
- **THEN** that server answers in `2026-12-24` and the other in `2026-12-25`, for an hour at most
