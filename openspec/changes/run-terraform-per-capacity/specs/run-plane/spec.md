# run-plane

## ADDED Requirements

### Requirement: Evidence has a time
A module SHALL say when its evidence was true, if it did not read it live. It SHALL take the newest evidence whose revision contains the accepted one, and SHALL NOT combine two documents. What it reads live beside a document SHALL count as of the time of the observation.

#### Scenario: Refresh after an apply
- **WHEN** a refresh ended after the apply that made a Capacity
- **THEN** the evidence is that of the refresh, with its time

#### Scenario: Evidence from before the change
- **WHEN** a change was merged and the newest evidence read a revision without it
- **THEN** that evidence is not used for the phase, which is `provisioning`
