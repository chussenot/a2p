# capacity-lifecycle Specification

## MODIFIED Requirements

### Requirement: Conditions name their source
Every inspected Capacity SHALL report three conditions, `Accepted`, `Applied` and `Available`, each with a status `True`, `False` or `Unknown`, a machine-readable reason, a message and its source: `gitlab`, `argocd`, `crossplane` or `kubernetes`. A condition SHALL be what its source said at the time of the observation. One whose source did not answer SHALL be `Unknown`, never a guess.

#### Scenario: Kubernetes does not answer
- **WHEN** GitLab answers and the Kubernetes API does not
- **THEN** `Available` is `Unknown` with the reason `kubernetes_unavailable`, the phase is `unknown`, and the desired state is still reported

### Requirement: Phases of a Capacity
The server SHALL report exactly one phase, from the evidence of its last observation: `requested`, `rejected`, `provisioning`, `reconciling`, `ready`, `degraded`, `drifted`, `failed`, `releasing`, `released` or `unknown`. The phase SHALL come with a reason. The rules of this specification SHALL be applied in the order given in the design's phase table.

#### Scenario: Requested
- **WHEN** the file is not on `main` and the latest request, which creates it, is `queued` or `submitted`
- **THEN** the phase is `requested`

#### Scenario: Rejected
- **WHEN** the file is not on `main` and the latest merge request, which creates it, was closed without being merged
- **THEN** the phase is `rejected`

#### Scenario: Ended
- **WHEN** the agent's Capacity was released or rejected, also when another agent has the name now
- **THEN** its own last state is reported, and a change or a release of a released one is refused with `already_released`

#### Scenario: Unknown Capacity
- **WHEN** the agent has no Capacity of that name in the registry, or only one whose creation never reached GitLab
- **THEN** the outcome is `not_found`

### Requirement: Ready needs live evidence
The phase SHALL be `ready` only when every resource of the Capacity was read from the live system in the same observation, matches the desired parameters, and is reported as working by its provider. A merged request, a successful pipeline or a synchronised application SHALL NOT be enough.

#### Scenario: Pipeline succeeded, resource absent
- **WHEN** the execution succeeded and a resource of the Capacity does not exist
- **THEN** the phase is not `ready`

#### Scenario: Everything matches
- **WHEN** every resource exists, matches the desired parameters and is working
- **THEN** the phase is `ready` and `Available` is `True`

#### Scenario: Unrelated failure
- **WHEN** the latest execution failed because of another Capacity and every resource of this one matches and works
- **THEN** the phase is `ready` and `Applied` is `False` with the reason of the failure
