# capacity-kafka

## MODIFIED Requirements

### Requirement: Parameters of a kafka
The kind `kafka` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 768 MiB of memory and 2048 MiB of storage, `medium` 2048 MiB and 8192 MiB. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `kafka` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: File of a kafka
For the plans of the code, the desired state SHALL be `platform/a2p-kafka/<name>.json`, one Argo CD Application named `a2p-kafka-<name>` that installs the chart `platform/kafka` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `kafka` is requested and released
- **THEN** no Application but `a2p-kafka` and its own changes
