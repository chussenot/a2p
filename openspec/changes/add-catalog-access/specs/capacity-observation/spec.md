# capacity-observation Specification

## MODIFIED Requirements

### Requirement: Reads cost no upstream call
An inspection and a list SHALL be answered from the database alone, for the Capacities of the calling agent only. The catalog of `catalog-access` SHALL be answered from the database alone too, for the Capacities of every agent, to a reader only.

#### Scenario: Agents that wait
- **WHEN** agents read Capacities 200 times within a minute
- **THEN** each read is answered, and neither GitLab nor Kubernetes received a call because of them

#### Scenario: Merged creation in a list
- **WHEN** a creation was merged and its Capacity was not observed since
- **THEN** a list still has it

#### Scenario: GitLab restarts
- **WHEN** GitLab does not answer for one minute
- **THEN** an inspection still gives the last state and its time

#### Scenario: Reader that waits
- **WHEN** a reader lists the catalog 200 times within a minute
- **THEN** each read is answered, and neither GitLab nor Kubernetes received a call because of them
