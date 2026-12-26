# agent-access Specification

## MODIFIED Requirements

### Requirement: Ownership
The agent that requested a Capacity SHALL be its owner, recorded by its id in the database; the file repeats it for people. Only the owner SHALL be able to inspect, change or release it over HTTP; an administrator can inspect and release it from the command line (`capacity-history`), and a reader can read it in the catalog (`catalog-access`). For any other agent the outcome SHALL be `not_found`, except that a request for a name in use has the outcome `name_unavailable`.

#### Scenario: Another agent inspects or releases
- **WHEN** an agent inspects, changes or releases a Capacity of another
- **THEN** the outcome is `not_found`, the same as for an id that does not exist

#### Scenario: Ownership after a release
- **WHEN** a Capacity is `released` and another agent requests the same name
- **THEN** the request is accepted and that agent is the owner

#### Scenario: Taken off main by hand
- **WHEN** the owner of the platform reverted the creation on `main`, its resources are gone, and an agent requests the name
- **THEN** the request is accepted and that agent is the owner

#### Scenario: Reader
- **WHEN** a reader lists the catalog
- **THEN** it reads the Capacities of every agent, and can inspect, change or release none with the agents' operations

### Requirement: Agents are authenticated by the registry
Every operation of the capability on Capacity SHALL require `Authorization: Bearer <token>`. The token SHALL be that of a credential in the registry that has neither ended nor been revoked, found by its SHA-256 digest and compared in constant time. The catalog of `catalog-access` has its own tokens and its own errors.

#### Scenario: Missing or unknown token
- **WHEN** a request has no token, or one that matches no valid credential
- **THEN** the answer is 401 `unauthorized` with `WWW-Authenticate: Bearer`, and neither GitLab nor Kubernetes was called

#### Scenario: Agent suspended
- **WHEN** the credential is valid and its agent is suspended
- **THEN** the answer is 403 `forbidden`, and neither GitLab nor Kubernetes was called

#### Scenario: Registry not answering
- **WHEN** the database does not answer
- **THEN** the answer is 503 `upstream_unavailable`, whatever the token
