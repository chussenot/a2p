# run-plane

## ADDED Requirements

### Requirement: A new version reaches Capacities step by step
What an engine runs for a Capacity, a chart or an image, SHALL be a version that its file states, not the newest of a branch, for every format after the first. A new version SHALL reach the Capacities of one placement by a reviewed change, for a first few and then for all, and SHALL be able to go back in the same way. A change that an agent requests SHALL keep the version.

#### Scenario: Chart changed in the repository
- **WHEN** a chart is changed on `main` and no rollout was made
- **THEN** no Capacity of format 2 changes

#### Scenario: Version that the platform did not list
- **WHEN** a file names a revision of a chart that the platform has not listed
- **THEN** the cluster refuses it, and the Capacity goes on with the version it has

#### Scenario: First one, then back
- **WHEN** a rollout to one Capacity is merged and then taken back
- **THEN** only this one was changed, and its history names both commits as changes without a request

#### Scenario: Change during a rollout
- **WHEN** a rollout reached a Capacity and not the others, and its owner requests a change
- **THEN** it keeps the new version, and the others keep the former one when they are changed
