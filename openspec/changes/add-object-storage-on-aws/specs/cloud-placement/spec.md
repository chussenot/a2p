# cloud-placement

## ADDED Requirements

### Requirement: A placement is prepared by its administrator
What an account or project must trust and offer SHALL be written as code in the repository and applied by whoever administers it, with their own credentials, once. a2p and its pipelines SHALL NOT be able to change it.

#### Scenario: The role that applies touches its own foundation
- **WHEN** the role for applying tries to change its own policies, the boundary, the trusted issuers, or the policy of the state bucket
- **THEN** the cloud refuses

### Requirement: Execution identities are short-lived and separate
Each placement SHALL have one identity for applying and one for planning, both obtained by federation for the time of a job. The one for applying SHALL trust only jobs that run in the requests' project on its protected `main`. The one for planning SHALL NOT be able to change anything or to read an object, a secret or another placement. No key of a cloud SHALL exist in GitLab, the cluster, the repository or a2p.

#### Scenario: Job of a branch
- **WHEN** a job of a branch asks for the identity that applies
- **THEN** the cloud refuses its token

#### Scenario: Job of a fork
- **WHEN** a job of a fork, whose definition its owner wrote, runs for a merge request from the requests' project and asks for the identity that plans
- **THEN** the cloud refuses its token

#### Scenario: Job of another placement
- **WHEN** a job on protected `main` that belongs to one placement asks for the identity that applies in another
- **THEN** the cloud refuses its token

#### Scenario: Scheduled look
- **WHEN** the scheduled job that only looks, on protected `main`, asks for the identity that applies in its own placement
- **THEN** the cloud refuses its token

### Requirement: Least privilege is a boundary
The identity that applies SHALL be able to make only the kinds of resource of its offerings, with a2p's names, and SHALL be able to give rights only below a boundary that it cannot change. It SHALL NOT be able to make users, keys, or roles without the boundary.

The documentation SHALL state what this identity could do to the data of its placement if it were taken over.

#### Scenario: Role without the boundary
- **WHEN** the identity that applies makes a role without the boundary, or removes it from one
- **THEN** the cloud refuses

#### Scenario: Data opened by a policy of the resource
- **WHEN** the identity that applies writes a policy on a bucket that names another account
- **THEN** the cloud refuses

### Requirement: Resources tell where they come from
Every resource that supports tags or labels SHALL have the id of the Capacity, the id of its owner, the placement and `managed-by`. The sessions of jobs SHALL carry the number of the pipeline. The audit log of the cloud SHALL lead to the request.

#### Scenario: From the audit log to the request
- **WHEN** an administrator finds the creation of a bucket in the audit log of the account
- **THEN** the identity token that the log has for the session gives the project and the branch, its name the pipeline, and `a2p capacity show` gives the request, the agent and the merge for the tag

### Requirement: Proof needs a real account
A requirement about a cloud SHALL count as proven only by a run against a real account or project. Tests against a mock or an emulator SHALL be named as such. Until it was proven, the documentation SHALL call an offering of that cloud unproven.

#### Scenario: No account available
- **WHEN** the scenario of a cloud could not be run
- **THEN** the change is not archived, its bead is blocked by the one for the owner, and nothing says that the cloud is supported
