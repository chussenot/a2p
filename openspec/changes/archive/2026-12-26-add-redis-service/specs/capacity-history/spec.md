# capacity-history Specification

## MODIFIED Requirements

### Requirement: An administrator can release a Capacity
`a2p capacity release` SHALL record a release in the name of the administrator, which a server submits as a merge request like any other. It SHALL NOT change GitLab or a resource itself, and SHALL be refused while a request for that Capacity is open, or while a living attachment names the Capacity, as `capacity-attachment` says.

#### Scenario: Agent revoked
- **WHEN** the Capacity of a revoked agent is released by an administrator and the merge request is merged
- **THEN** its resources are removed, and the history names the administrator for the release and the agent for the creation

#### Scenario: Service in use
- **WHEN** an administrator releases a `redis` that an attachment names
- **THEN** the command exits with 1, names the attachment, and nothing is recorded
