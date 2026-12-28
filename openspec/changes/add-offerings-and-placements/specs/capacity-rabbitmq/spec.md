# capacity-rabbitmq

## MODIFIED Requirements

### Requirement: Parameters of a rabbitmq
The kind `rabbitmq` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 384 MiB of memory and 1024 MiB of storage, `medium` 1024 MiB and 4096 MiB. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `rabbitmq` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: File of a rabbitmq
For the plans of the code, the desired state SHALL be `platform/a2p-rabbitmq/<name>.json`, one Argo CD Application named `a2p-rmq-<name>` that installs the chart `platform/rabbitmq` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `rabbitmq` is requested and released
- **THEN** no Application but `a2p-rabbitmq` and its own changes
