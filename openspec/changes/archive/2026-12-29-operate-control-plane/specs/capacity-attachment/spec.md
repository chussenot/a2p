# capacity-attachment

## MODIFIED Requirements

### Requirement: Phase of an attachment
The phase of an attachment SHALL be the first of these that applies: what the rules of a cache give for its Application, unless that is `ready`; `reconciling` while an operation runs; `degraded` with a fixed message that asks for another rotation when the last operation synchronized some resources only, or was one that runs no job; `degraded` with Argo CD's message when the last operation failed; `ready` when it was for the desired source, of whatever commit its chart was; else `reconciling`.

#### Scenario: Job still running
- **WHEN** Argo CD reports the Application `Synced` and `Healthy` and the job has not ended
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Operation of the former rotation
- **WHEN** the rotation was changed and the last operation that succeeded was for the former one
- **THEN** the phase is `reconciling`

#### Scenario: New commit of the chart that changes nothing
- **WHEN** an attachment gets a new commit of its chart, and Argo CD finds nothing to change
- **THEN** no operation begins, the credential is the one that was delivered, and the phase is `ready`

#### Scenario: No operation yet
- **WHEN** the Application has no recorded operation
- **THEN** the phase is `reconciling`

#### Scenario: Service down
- **WHEN** the job cannot reach the service
- **THEN** the phase is `reconciling` with the failure while Argo CD retries, `degraded` once it gave up, and the credential of the former rotation is as it was

#### Scenario: Object that Kubernetes refuses
- **WHEN** Kubernetes refuses an object of the attachment, as when its namespace does not exist yet
- **THEN** the phase is `degraded` with the refusal, as for a cache, also while Argo CD retries; it is `ready` by itself if the cause ends before the retries do, and after that the remedy is another rotation
