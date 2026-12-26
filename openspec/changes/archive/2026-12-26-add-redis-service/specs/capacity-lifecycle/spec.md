# capacity-lifecycle Specification

## MODIFIED Requirements

### Requirement: Ready needs live evidence
The phase SHALL be `ready` only when every resource of the Capacity was read from the live system in the same observation, matches the desired parameters, and is reported as working by its provider. A merged request, a successful pipeline or a synchronised application SHALL NOT be enough. For an attachment, the resource is its Application, and what is read from it is the operation that ran the job, as `capacity-attachment` says: the Secret is not read.

#### Scenario: Pipeline succeeded, resource absent
- **WHEN** the execution succeeded and a resource of the Capacity does not exist
- **THEN** the phase is not `ready`

#### Scenario: Everything matches
- **WHEN** every resource exists, matches the desired parameters and is working
- **THEN** the phase is `ready` and `Available` is `True`

#### Scenario: Unrelated failure
- **WHEN** the latest execution failed because of another Capacity and every resource of this one matches and works
- **THEN** the phase is `ready` and `Applied` is `False` with the reason of the failure

#### Scenario: Attachment that is synchronised and whose job has not succeeded
- **WHEN** the Application of an attachment is `Synced` and `Healthy` and its last operation is not a whole synchronization that succeeded
- **THEN** the phase is not `ready`

### Requirement: Reconciliation is separate from execution
When the provider's object matches the desired parameters and its provider has not reported it as working yet, the phase SHALL be `reconciling`. When the provider reports an error on it, the phase SHALL be `degraded`, with the provider's message. An attachment that its provider repaired without delivering its credential SHALL be `degraded` too, with the message of `capacity-attachment`, though the provider reports no error.

#### Scenario: Accepted by the cluster, not working yet
- **WHEN** the object matches and its provider reports neither success nor an error
- **THEN** the phase is `reconciling`

#### Scenario: Provider error
- **WHEN** the object matches and its provider reports an error
- **THEN** the phase is `degraded` and `Available` is `False` with the provider's message

#### Scenario: Repaired attachment
- **WHEN** Argo CD repaired an attachment with an operation of some resources only, which succeeded
- **THEN** the phase is `degraded` with the fixed message that asks for another rotation
