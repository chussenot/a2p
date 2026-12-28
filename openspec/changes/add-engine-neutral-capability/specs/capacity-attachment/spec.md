# capacity-attachment

## ADDED Requirements

### Requirement: A reference is of the negotiated version
A request SHALL NOT be able to name, as its service, a Capacity of a kind that the negotiated version does not have. The outcome SHALL be that of a service that does not exist, with the same message. An outcome `in_use` SHALL name the Capacities whose kinds the version has, and only count the others.

#### Scenario: Service of a later kind
- **WHEN** an agent owns a Capacity of an attachable kind of `2027-01-01`, and its profile declares `2026-12-25` only
- **THEN** an attachment to it has the outcome `invalid_parameters` at `$.parameters.service`, with the message for a service that nobody has, and nothing is written

#### Scenario: Used by a later kind
- **WHEN** the agent releases a namespace, in `2026-12-25`, that a Capacity of a later kind names
- **THEN** the outcome is `in_use`, and its message says that one other Capacity uses it, without its kind or name
