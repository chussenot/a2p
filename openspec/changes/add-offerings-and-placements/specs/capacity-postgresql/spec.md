# capacity-postgresql

## MODIFIED Requirements

### Requirement: Parameters of a postgresql
The kind `postgresql` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 256 MiB of memory, 1024 MiB of storage and 30 connections; `medium` 1024 MiB, 4096 MiB and 100. Its description SHALL state the numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `postgresql` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

### Requirement: File of a postgresql
For the plans of the code, the desired state SHALL be `platform/a2p-postgresql/<name>.json`, one Argo CD Application named `a2p-pg-<name>` that installs the chart `platform/postgresql` of the repository, with the name, the owner, the plan and the three numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a `postgresql` is requested and released
- **THEN** no Application but `a2p-postgresql` and its own changes
