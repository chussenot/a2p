# capacity-observation

## MODIFIED Requirements

### Requirement: Requests are concluded from evidence
A merged request SHALL become `succeeded` only when an observation that started after its merge found the Capacity `ready`, or `released` for a release, and `failed` when it found it `failed`. A failed one SHALL become `succeeded` when the evidence does. The execution SHALL be recorded as `capacity-execution` says, whatever the engine.

#### Scenario: Terraform applied in part
- **WHEN** the pipeline fails after it made one of the resources
- **THEN** the request is `failed` with the reason `partially_applied` and the pipeline's number, and `succeeded` after the owner ran it again

#### Scenario: Merge is not success
- **WHEN** a request is merged and Argo CD has not compared the commit yet
- **THEN** the request stays `merged`

#### Scenario: Opened again and observed first
- **WHEN** a request that was rejected is opened again and merged, and an observation sees the result before the merge is recorded
- **THEN** no other request is concluded on it, the Capacity does not end, and no change by hand is recorded
