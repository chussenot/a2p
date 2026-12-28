# ucp-discovery

## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: The latest common version of three
An agent whose profile declares several versions SHALL get the latest that the server has, and SHALL be able to stay at a former one by not declaring a later one.

#### Scenario: All three
- **WHEN** the platform's profile declares the capability in all three versions
- **THEN** the envelope names `2027-01-01`

#### Scenario: Agent that stays
- **WHEN** the platform's profile declares `2026-12-24` and `2026-12-25`
- **THEN** the envelope names `2026-12-25`, as before
