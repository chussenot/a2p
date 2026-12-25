# agent-access Specification

## MODIFIED Requirements

### Requirement: The agent matches its profile
The registry SHALL bind each agent to the address of its UCP profile. A request whose `UCP-Agent` header names another profile SHALL be refused with 403 `forbidden`.

#### Scenario: Another agent's profile
- **WHEN** an agent authenticates with its token and names the profile of another
- **THEN** the answer is 403 and that profile is not fetched

### Requirement: Policy per agent
An agent SHALL be able to request only the kinds that the version of its policy in force at that request names, within its limits. For any other kind, existing or not, the answer SHALL be 403 `forbidden`. A value outside the range of the kind SHALL have the outcome `invalid_parameters`, and one above the limit of the policy `limit_exceeded`, with the limit.

#### Scenario: Kind not allowed
- **WHEN** an agent requests a kind that its policy does not name
- **THEN** the answer is 403 and nothing is written on its behalf

#### Scenario: Value above the limit
- **WHEN** an agent limited to 1000 millicores requests 2000, in a request or in a change
- **THEN** the outcome is `limit_exceeded`, its message states 1000, and nothing is written

#### Scenario: Release after a policy was reduced
- **WHEN** an agent releases a Capacity it owns whose kind its policy no longer names
- **THEN** the release is accepted

## REMOVED Requirements

### Requirement: Agents are authenticated
**Reason**: Agents are no longer in the configuration.
**Migration**: `Agents are authenticated by the registry`, in this change.

## ADDED Requirements

### Requirement: Agents are authenticated by the registry
Every operation on Capacity SHALL require `Authorization: Bearer <token>`. The token SHALL be that of a credential in the registry that has neither ended nor been revoked, found by its SHA-256 digest and compared in constant time.

#### Scenario: Missing or unknown token
- **WHEN** a request has no token, or one that matches no valid credential
- **THEN** the answer is 401 `unauthorized` with `WWW-Authenticate: Bearer`, and neither GitLab nor Kubernetes was called

#### Scenario: Agent suspended
- **WHEN** the credential is valid and its agent is suspended
- **THEN** the answer is 403 `forbidden`, and neither GitLab nor Kubernetes was called

#### Scenario: Registry not answering
- **WHEN** the database does not answer
- **THEN** the answer is 503 `upstream_unavailable`, whatever the token
