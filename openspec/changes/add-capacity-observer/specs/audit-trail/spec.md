# audit-trail Specification

## ADDED Requirements

### Requirement: Observations are recorded as events
When an observation differs from the last one in the phase, a condition or the state of a resource, the difference SHALL be an event with the source and the time of the observation. The end of a request SHALL be one too. An observation without a difference SHALL add no event.

#### Scenario: Creation provided by Crossplane
- **WHEN** a merged creation becomes `ready`
- **THEN** the events give the transitions `requested`, `provisioning`, `ready` in order, with any in between, and the source of each condition that changed

#### Scenario: Quiet Capacity
- **WHEN** a Capacity stays `ready` through 20 observations
- **THEN** no event is added
