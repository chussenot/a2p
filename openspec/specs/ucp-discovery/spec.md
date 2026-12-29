# ucp-discovery Specification

## Purpose

How an agent discovers the server and agrees with it on what both support, following UCP version 2026-08-25, and exactly which part of UCP the server claims.

## Requirements

### Requirement: Business profile
`GET /.well-known/ucp` SHALL answer, without authentication, with a business profile that is valid against the official schema of UCP 2026-08-25. It SHALL declare that version, one service `io.github.chussenot.platform` with the transport `rest` and one capability `io.github.chussenot.platform.capacity`, each with one entry per version of the server, `2026-12-24`, `2026-12-25` and `2027-01-01`, one endpoint, and empty `payment_handlers`.

#### Scenario: Discovery
- **WHEN** a client requests `/.well-known/ucp`
- **THEN** the answer is 200 with `application/json`, and the official schema `profile.json#/$defs/business_schema` accepts it

#### Scenario: What is not claimed
- **WHEN** the profile is read
- **THEN** it declares no `dev.ucp.*` service or capability, no other transport, no `supported_versions` and no signing key

#### Scenario: Two versions
- **WHEN** a client that knows the two former versions reads the profile
- **THEN** their entries are those it read before, apart from the entry that was added

#### Scenario: Three versions
- **WHEN** the profile is read
- **THEN** the service and the capability have three entries each, every entry names the schema of its own version, all name the one page of the specification, which says what came with each version, and the entries of the service have one endpoint

### Requirement: Profile caching
The profile SHALL be served with `Cache-Control: public, max-age=300` and an `ETag`, SHALL answer a matching `If-None-Match` with 304, and SHALL never redirect.

#### Scenario: Revalidation
- **WHEN** a client sends the `ETag` it received
- **THEN** the answer is 304 without a body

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

### Requirement: The platform advertises its profile
Every operation of the capability on Capacity SHALL require a `UCP-Agent` header that is an RFC 8941 dictionary with a string member `profile`. When it is missing, malformed, not an `https` address, or its host does not resolve, the answer SHALL be 400 `invalid_profile_url`. The catalog of `catalog-access` is not an operation of the capability: it SHALL need no such header and SHALL have no envelope.

#### Scenario: Missing header
- **WHEN** an authenticated agent sends no `UCP-Agent`
- **THEN** the answer is 400 `invalid_profile_url`

#### Scenario: Reader without the header
- **WHEN** a reader lists the catalog without a `UCP-Agent` header
- **THEN** the answer is 200, and it has no member `ucp`

### Requirement: Platform profile resolution
The server SHALL fetch the agent's profile over HTTPS, without following redirects, within 5 seconds and 256 KiB, and cache it for its `max-age`, at least 60 seconds and at most one hour. A failed fetch SHALL be answered with 424 `profile_unreachable` and not repeated for 10 seconds. An invalid document SHALL be answered with 422 `profile_malformed`.

#### Scenario: Profile does not answer
- **WHEN** the profile's host is down, answers with an error or redirects
- **THEN** the answer is 424 `profile_unreachable`

#### Scenario: Profile that is not one
- **WHEN** the document is not JSON, or fails one of the checks listed in the design, such as a capability without `schema`
- **THEN** the answer is 422 `profile_malformed`

#### Scenario: Cached profile
- **WHEN** the same agent sends a second request within a minute
- **THEN** its profile is not fetched again

### Requirement: Only registered and public profile addresses
The server SHALL fetch only profile addresses of agents in the registry, once their token was accepted. It SHALL refuse to connect to an address that resolves to a special-use IP, checked at the connection, except in networks that the configuration lists for this, and loopback when the server itself listens on loopback. No configuration SHALL open link-local addresses, or those where AWS or Google Cloud gives credentials to a machine.

#### Scenario: Private address
- **WHEN** a configured profile's host resolves to `169.254.169.254` or `10.0.0.1`
- **THEN** no connection is made and the answer is 424 `profile_unreachable`

#### Scenario: Network of the company
- **WHEN** the configuration lists `10.20.0.0/16` and the profiles of two agents resolve to `10.20.0.1` and `10.21.0.1`
- **THEN** the first one is fetched, and no connection is made for the second

#### Scenario: Metadata of a cloud
- **WHEN** the configuration lists a network that contains `169.254.169.254`
- **THEN** the server does not start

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

### Requirement: Envelope
Every answer with the status 200 or 202 to an operation of the capability on Capacity SHALL have a member `ucp` with the version `2026-08-25`, the status `success` or `error`, and the negotiated capability with its version, or no capability when none is common.

#### Scenario: Accepted request
- **WHEN** a request is accepted
- **THEN** `ucp.status` is `success` and `ucp.capabilities` has only `io.github.chussenot.platform.capacity`

### Requirement: Transport security
The server SHALL speak HTTPS with TLS 1.3 or later when it is given a certificate, and SHALL refuse to start without one unless it listens on loopback only. The profile SHALL always declare an `https` endpoint.

#### Scenario: Plain HTTP on every interface
- **WHEN** the server is configured to listen on `0.0.0.0` without a certificate
- **THEN** it exits with an error before listening

### Requirement: Stated conformance
The documentation SHALL state which rules of UCP 2026-08-25 were verified, by which test, which were not, and that passing them is not certification. It SHALL NOT claim conformance to a capability of `dev.ucp.*`.

#### Scenario: Reader checks a claim
- **WHEN** a reader opens the UCP reference page
- **THEN** each claim names the test that proves it, and the unverified rules are listed

### Requirement: The latest common version of three
An agent whose profile declares several versions SHALL get the latest that the server has, and SHALL be able to stay at a former one by not declaring a later one.

#### Scenario: All three
- **WHEN** the platform's profile declares the capability in all three versions
- **THEN** the envelope names `2027-01-01`

#### Scenario: Agent that stays
- **WHEN** the platform's profile declares `2026-12-24` and `2026-12-25`
- **THEN** the envelope names `2026-12-25`, as before
