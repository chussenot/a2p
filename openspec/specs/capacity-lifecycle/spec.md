# capacity-lifecycle Specification

## Purpose

Defines what a Capacity is and the phases it goes through, so that every answer about one rests on evidence from the system that owns the fact, whatever tool provisions it.

## Requirements

### Requirement: Identity of a Capacity
A Capacity SHALL be identified by `<kind>.<name>`. The kind is one the server supports. The name SHALL match `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`. Every resource made for it, except inside a namespace of its own, SHALL have a name that starts with the prefix of its kind, `a2p-<prefix>-`, and the annotation `a2p.chussenot.github.io/owner`, so that it cannot collide with one written by hand or of another kind.

#### Scenario: Valid identity
- **WHEN** an agent requests the kind `namespace` with the name `team-a`
- **THEN** the Capacity's id is `namespace.team-a` and its namespace is named `a2p-ns-team-a`

#### Scenario: Name that is not allowed
- **WHEN** a request has the name `Team_A`, `-a`, `a-`, an empty name or one of 41 characters
- **THEN** the outcome is `invalid_parameters` and nothing is written

### Requirement: Desired state is the file on main
The desired state of a Capacity SHALL be one file, at a path derived from its kind and name and from the module and the placement that were recorded for it, on the branch `main` of the GitLab project. It holds the owner and the parameters, and the settings of its offering when it has any. A file on another branch, or an open merge request, SHALL NOT be reported as desired state.

#### Scenario: Request not merged
- **WHEN** the merge request that adds the file is open
- **THEN** the condition `Accepted` is `False` and the phase is `requested`

#### Scenario: Request merged
- **WHEN** the file is on `main`
- **THEN** the condition `Accepted` is `True` with the source `gitlab`

#### Scenario: Same name in two placements
- **WHEN** an agent has `redis.orders` in one placement and anyone requests `redis.orders` that would be made in another
- **THEN** the outcome is that of a name that is taken, also when the database does not know the first one and only `main` has its file

### Requirement: Conditions name their source
Every inspected Capacity SHALL report three conditions, `Accepted`, `Applied` and `Available`, each with a status `True`, `False` or `Unknown`, a machine-readable reason, a message and, before `2027-01-01`, its source: `gitlab`, `argocd`, `crossplane` or `kubernetes`. A condition SHALL be what its source said at the time of the observation, or of the dated evidence that counts. One whose source did not answer SHALL be `Unknown`, never a guess.

#### Scenario: Kubernetes does not answer
- **WHEN** GitLab answers and the Kubernetes API does not
- **THEN** `Available` is `Unknown` with the reason `kubernetes_unavailable`, or `provider_unavailable` from `2027-01-01` on, the phase is `unknown`, and the desired state is still reported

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

### Requirement: Merged is not provisioned
Between the merge and the end of the execution, while the resources do not match, the phase SHALL be `provisioning`, with a reason that says what is awaited: `awaiting_execution` when the executing system has not started on a revision that contains the accepted one, `executing` when it has.

#### Scenario: Merged, no pipeline yet
- **WHEN** the file is on `main`, no resource matches it, and the executing system has not seen that revision
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Execution under way
- **WHEN** the executing system is working on a revision that contains the accepted one, and the resources do not match yet
- **THEN** the phase is `provisioning` with the reason `executing`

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

### Requirement: Failure after the merge
When the execution of a revision that contains the accepted one ended without success and the resources do not match, the phase SHALL be `failed`. The reason SHALL be `execution_canceled`, `execution_failed`, or `partially_applied` when it failed and some of the resources match. `failed` is not final: the phase SHALL change as soon as the evidence does.

#### Scenario: Partial execution
- **WHEN** the execution failed, one resource of the Capacity matches and another is absent
- **THEN** the phase is `failed` with the reason `partially_applied`, and each resource is listed with its own state

#### Scenario: Recovery by a new execution
- **WHEN** a failed execution is run again by the owner and succeeds
- **THEN** the phase becomes `ready` without any action by the agent or the server

### Requirement: Drift is reported, not repaired
When an execution that contains the accepted revision succeeded and a resource differs from the desired parameters or is absent, the phase SHALL be `drifted`. The server SHALL NOT correct it.

#### Scenario: Resource changed by hand
- **WHEN** a resource of a Capacity that was `ready` is changed outside git
- **THEN** the phase is `drifted` and the resource is listed as `different`

#### Scenario: Resource deleted by hand
- **WHEN** a resource of a Capacity that was `ready` is deleted outside git
- **THEN** the phase is `drifted` and the resource is listed as `absent`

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

### Requirement: The latest change is reported apart from the phase
An inspected Capacity SHALL report its latest change: its number, action, address, times of submission and merge, state `open`, `merged` or `closed`, the state of its plan, and whether GitLab can merge it. A change of an existing Capacity that is open or closed SHALL NOT alter the phase, which describes `main`.

#### Scenario: Change with a failed plan
- **WHEN** the Terraform plan of an open merge request failed
- **THEN** the change is `open` with the plan `failed`, and the phase does not change

#### Scenario: Change refused by the owner
- **WHEN** the merge request that changes a `ready` Capacity is closed without being merged
- **THEN** the change is `closed`, the phase is `ready` and the parameters are those of `main`

#### Scenario: No change known
- **WHEN** the file is on `main` and GitLab has no merge request for it, for example because GitLab was built again
- **THEN** the change is absent and the phase is decided as usual

#### Scenario: Conflict with main
- **WHEN** GitLab reports that the merge request conflicts with `main` or is behind it
- **THEN** the change reports `conflict` or `needs_rebase`

### Requirement: Dated evidence
Evidence that an engine wrote down at a time SHALL count only when it is one document, made from a revision that contains the accepted one, and not older than its placement allows (`capacity-observation`). Every phase SHALL follow from it by the rules for live evidence.

#### Scenario: Dated evidence
- **WHEN** the newest evidence of the engine is from after the accepted revision, every resource matches in it, and its age is allowed
- **THEN** the phase is `ready`

#### Scenario: Dated evidence from before the change
- **WHEN** the newest evidence is from before the accepted revision
- **THEN** the phase is not `ready`
