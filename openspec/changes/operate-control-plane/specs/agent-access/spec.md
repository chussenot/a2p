# agent-access

## ADDED Requirements

### Requirement: Limit on the number of Capacities
A policy SHALL be able to state, per kind, the most Capacities an agent can have at a time, counting each that has not ended. A request for one more SHALL have the outcome `limit_exceeded`, with the limit in its message. Two requests at the same time SHALL NOT exceed it together. A lower limit SHALL end nothing that exists.

#### Scenario: One too many
- **WHEN** an agent with a limit of 3 `postgresql` has 2 that are `ready` and 1 that is `requested`, and requests another
- **THEN** the outcome is `limit_exceeded` and nothing is written

#### Scenario: Two at once
- **WHEN** an agent with room for one sends two requests to two servers
- **THEN** one is accepted

#### Scenario: Limit lowered
- **WHEN** the limit is set below what the agent has
- **THEN** its Capacities stay, can be changed and released, and no new one is accepted
