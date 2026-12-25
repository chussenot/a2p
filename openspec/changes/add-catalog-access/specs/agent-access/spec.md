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
