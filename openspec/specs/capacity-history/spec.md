# capacity-history Specification

## Purpose

How the recorded life of a Capacity can be read, by its owner and by an administrator, long after the merge requests, the branches and the resources are gone.

## Requirements

### Requirement: An agent reads its own history
`GET /capacities/{id}/history` SHALL give the calling agent its requests for that id, with their parameters, policy version, state, merge request and execution, and the events of those Capacities, newest first and in pages. It SHALL NOT reveal another agent's Capacity, an administrator's act on an agent, or who decided in GitLab.

#### Scenario: From request to release
- **WHEN** an agent created, changed and released a Capacity
- **THEN** its history has three requests, each with its merge request and its end, and the phases with their times

#### Scenario: Another agent
- **WHEN** an agent asks for the history of a Capacity it never had
- **THEN** the outcome is `not_found`, whether or not it exists

#### Scenario: Name used by two agents in turn
- **WHEN** a name was released by one agent and requested by another
- **THEN** each reads only its own part

#### Scenario: Pages
- **WHEN** there are more events than the limit
- **THEN** following `next` gives each event once, also when new ones arrive meanwhile

### Requirement: An administrator reads everything
`a2p capacity show` SHALL give, for a Capacity that lives or ended: who requested it and who answers for that agent, the parameters at first and after each change, the policy that allowed each request, the merge request, commit and GitLab user of each decision, the pipeline if any, when it became ready, whether it was degraded or drifted, who released it and whether the removal succeeded.

#### Scenario: The eleven questions
- **WHEN** a Capacity was created, changed and released, and its agent renamed and revoked
- **THEN** each question above is answered from the command's JSON alone

#### Scenario: GitLab gone
- **WHEN** the project was deleted from GitLab
- **THEN** the answer is the same

### Requirement: Audit events can be queried
`a2p audit` SHALL list events by agent, Capacity, request, type and time, in the order they were recorded, as a table or as JSON. It SHALL need an administrator's connection.

#### Scenario: What an administrator did
- **WHEN** the events are listed for one agent
- **THEN** its creation, the changes of its policy and its credentials are there, with the administrator's name

#### Scenario: With the server's connection
- **WHEN** it is run with the server's connection string
- **THEN** it exits with 1

### Requirement: An administrator can release a Capacity
`a2p capacity release` SHALL record a release in the name of the administrator, which a server submits as a merge request like any other. It SHALL NOT change GitLab or a resource itself, and SHALL be refused while a request for that Capacity is open, or while a living attachment names the Capacity, as `capacity-attachment` says.

#### Scenario: Agent revoked
- **WHEN** the Capacity of a revoked agent is released by an administrator and the merge request is merged
- **THEN** its resources are removed, and the history names the administrator for the release and the agent for the creation

#### Scenario: Service in use
- **WHEN** an administrator releases a `redis` that an attachment names
- **THEN** the command exits with 1, names the attachment, and nothing is recorded

### Requirement: History survives
The history SHALL be the same after a restart of the server, the removal of branches, a change of an agent's name, and a backup followed by a restore.

#### Scenario: Restore
- **WHEN** the database is saved, removed and restored
- **THEN** the history of each Capacity is identical

### Requirement: The layers are explained
The documentation SHALL tell apart the desired state, an accepted change, a provisioning operation, the observed state and the availability of a Capacity: which system holds each, where a2p shows it, and how old it can be.

#### Scenario: New reader
- **WHEN** a reader asks why a merged request is not `ready`
- **THEN** one page says which of the five to look at, and the command or field that shows it
