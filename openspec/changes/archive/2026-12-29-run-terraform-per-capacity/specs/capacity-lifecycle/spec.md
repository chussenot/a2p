# capacity-lifecycle

## RENAMED Requirements

- FROM: `### Requirement: Ready needs live evidence`
- TO: `### Requirement: Ready needs evidence of what exists`

## ADDED Requirements

### Requirement: Dated evidence
Evidence that an engine wrote down at a time SHALL count only when it is one document, made from a revision that contains the accepted one, and not older than its placement allows (`capacity-observation`). Every phase SHALL follow from it by the rules for live evidence.

#### Scenario: Dated evidence
- **WHEN** the newest evidence of the engine is from after the accepted revision, every resource matches in it, and its age is allowed
- **THEN** the phase is `ready`

#### Scenario: Dated evidence from before the change
- **WHEN** the newest evidence is from before the accepted revision
- **THEN** the phase is not `ready`

## MODIFIED Requirements

### Requirement: Ready needs evidence of what exists
The phase SHALL be `ready` only when every resource of the Capacity was read live in the same observation or stands in dated evidence that counts, matches the desired parameters, and is reported as working by its provider. A merged request, a successful pipeline or a synchronised application SHALL NOT be enough. For an attachment, the resource is its Application, and what is read from it is the operation that ran the job, as `capacity-attachment` says: the Secret is not read.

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

### Requirement: Conditions name their source
Every inspected Capacity SHALL report three conditions, `Accepted`, `Applied` and `Available`, each with a status `True`, `False` or `Unknown`, a machine-readable reason, a message and its source: `gitlab`, `argocd`, `crossplane` or `kubernetes`. A condition SHALL be what its source said at the time of the observation, or of the dated evidence that counts. One whose source did not answer SHALL be `Unknown`, never a guess.

#### Scenario: Kubernetes does not answer
- **WHEN** GitLab answers and the Kubernetes API does not
- **THEN** `Available` is `Unknown` with the reason `kubernetes_unavailable`, the phase is `unknown`, and the desired state is still reported

### Requirement: Release ends when the resources are gone
Once the file has been removed from `main`, the phase SHALL be `released` only when no resource of the Capacity exists and an execution that contains the removal succeeded. Before that it SHALL be `releasing`, or `failed` with the reason `release_failed` when the execution ended without success or the end cannot be proven; and `unknown`, as in any other phase, while the evidence cannot be read or is too old. A release that is not merged SHALL NOT change the phase.

#### Scenario: Release requested
- **WHEN** a Capacity is `ready` and the merge request that removes its file is open
- **THEN** the phase is still `ready` and the change is reported as `open`

#### Scenario: Release merged, resources still there
- **WHEN** the file is gone from `main` and a resource exists
- **THEN** the phase is `releasing`

#### Scenario: Creation still queued
- **WHEN** a creation and its release are both merged, neither was executed, and no resource exists
- **THEN** the phase is `releasing` with the reason `awaiting_execution`, and the name is not free

#### Scenario: Provider still removing
- **WHEN** the execution succeeded and a resource is still terminating
- **THEN** the phase is `releasing` with the reason `awaiting_provider`

#### Scenario: Released
- **WHEN** the file is gone from `main`, the removal was executed and no resource exists
- **THEN** the phase is `released`

#### Scenario: Requested again after a release
- **WHEN** a Capacity is `released` and a new merge request that creates it is open
- **THEN** the phase is `requested`
