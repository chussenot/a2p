# audit-trail Specification

## Purpose

The durable account of what was asked, decided, done and observed, by whom and when, that no one who uses a2p can rewrite.

## Requirements

### Requirement: Structured events
Each event SHALL have an id, a time, a type from a fixed list, a category, the type and the id of its actor and the system it comes from, and as they apply: agent, Capacity, request, correlation id, states before and after, outcome, class of error and typed details. The categories SHALL tell apart an agent's intent, an administrator's act, a write to GitLab, an observation of GitLab, an observation of a provider and a transition.

#### Scenario: Reading one
- **WHEN** an event is read as JSON
- **THEN** a program finds who, what, when and from where without reading a text

### Requirement: Append only
An event SHALL be written in the transaction of what it describes. No role SHALL be able to change or remove one through a2p, and the database SHALL refuse it to the server's role and to administrators.

#### Scenario: Change or removal
- **WHEN** an `UPDATE`, `DELETE` or `TRUNCATE` of events is sent as the server or as an administrator
- **THEN** the database refuses

#### Scenario: Forged act
- **WHEN** the server's role inserts an event of the category `administration`, or one that names an administrator as its recorder
- **THEN** the database refuses the first and records the server's role for the second

#### Scenario: Act that fails
- **WHEN** the transaction of an act is rolled back
- **THEN** there is no event of it, and there is never an act without its event

### Requirement: No secret in an event
No event SHALL contain a token, a digest of one, an `Authorization` header, an idempotency key or a digest of one, or a body as it was received.

#### Scenario: Search
- **WHEN** all events of a full run are searched for the tokens and keys that were used, and their digests
- **THEN** none is found

### Requirement: Administration is recorded
Every creation, import, update, suspension, reactivation and revocation of an agent, every new version of a policy, and every credential made, set to end or revoked SHALL be an event with the administrator's name and the values before and after.

#### Scenario: Policy changed
- **WHEN** an administrator changes a limit
- **THEN** the event names the administrator, both versions and both documents

#### Scenario: Rotation
- **WHEN** a token is rotated
- **THEN** events name the new credential, those that end and when, and the administrator

### Requirement: Records are kept
a2p SHALL keep agents, policies, credentials' metadata, requests and events without limit of time and SHALL offer no command that removes one. The documentation SHALL say how much space they take.

#### Scenario: Agent revoked long ago
- **WHEN** an administrator asks for what a revoked agent did
- **THEN** it is all there

### Requirement: Requests are recorded as events
The acceptance of a request, each write to GitLab that succeeded, a failure to write when its class changes, the end as `not_submitted`, and each decision seen in GitLab SHALL be an event that names the request, the Capacity, the agent, the correlation id and the branch, commit or merge request concerned. A decision SHALL name the GitLab user who took it as its actor.

#### Scenario: From intent to merge
- **WHEN** a request was accepted, delivered and merged
- **THEN** its events are `request.accepted` by the agent, `request.branch_created` and `request.submitted` by the server, and `request.merged` by the GitLab user, in that order

#### Scenario: GitLab down for an hour
- **WHEN** a request is tried again for an hour without success
- **THEN** there is one event for the failure and not one per attempt

### Requirement: Observations are recorded as events
When an observation differs from the last one in the phase, a condition or the state of a resource, the difference SHALL be an event with the source and the time of the observation. The end of a request SHALL be one too. An observation without a difference SHALL add no event.

#### Scenario: Creation provided by Crossplane
- **WHEN** a merged creation becomes `ready`
- **THEN** the events give the transitions `requested`, `provisioning`, `ready` in order, with any in between, and the source of each condition that changed

#### Scenario: Quiet Capacity
- **WHEN** a Capacity stays `ready` through 20 observations
- **THEN** no event is added

#### Scenario: Request that was not merged
- **WHEN** a resource changes after a later request for its Capacity was rejected
- **THEN** the events are those of the request that was merged
