# capacity-redis

## MODIFIED Requirements

### Requirement: Parameters of a redis
The kind `redis` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 64 MiB of memory and 512 MiB of storage, `medium` 256 MiB and 2048 MiB. Its description SHALL state these numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `redis` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

#### Scenario: Change of plan
- **WHEN** the owner of a `redis` of the plan `small`, whose policy allows both plans, sends a change with the plan `medium`
- **THEN** the outcome is `invalid_parameters`, its message says that the plan cannot be changed, and nothing is written

### Requirement: File of a redis
For the plans of the code, the desired state SHALL be `platform/a2p-redis/<name>.json`, one Argo CD Application named `a2p-redis-<name>` that installs the chart `platform/redis` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Reviewer reads the merge request
- **WHEN** a `redis` of the plan `small` is requested
- **THEN** the file of the merge request has `"memoryMiB": 64` and `"storageMiB": 512`

#### Scenario: Beside the platform's Applications
- **WHEN** a `redis` is requested and released
- **THEN** no Application but `a2p-redis` and its own changes
