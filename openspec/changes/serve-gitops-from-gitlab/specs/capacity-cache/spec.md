# capacity-cache Specification

## MODIFIED Requirements

### Requirement: Execution of a cache
Two synchronisations SHALL be told apart: that of the Application `a2p-caches`, which creates, changes or removes the cache's Application, is the execution; that of the cache's own Application is the reconciliation. The delivery rules SHALL apply to the first.

#### Scenario: Not delivered
- **WHEN** the merge request is merged and Argo CD has not compared that revision yet
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Object that Kubernetes refuses
- **WHEN** Kubernetes refuses an object of the cache and Argo CD is still trying again
- **THEN** the phase is `degraded` with the message of the refusal

#### Scenario: Chart that cannot be rendered
- **WHEN** the cache's Application exists as desired and Argo CD reports an error in rendering or applying it
- **THEN** the phase is `degraded` with Argo CD's message
