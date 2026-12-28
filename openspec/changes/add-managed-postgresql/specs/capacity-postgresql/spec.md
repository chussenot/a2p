# capacity-postgresql

## ADDED Requirements

### Requirement: Plans in the cluster and managed plans
`small` and `medium` SHALL stay what they are. A plan of the configuration that a cloud provides is a *managed* plan. The requirements that name the chart, the pod, the volume, the namespace or the Application of a `postgresql` SHALL be about the former; attachments, rights and refusals SHALL be the same for both.

#### Scenario: One word
- **WHEN** an agent that has a `small` requests another with a managed plan and an attachment to it
- **THEN** the requests differ in the plan and the names only, and the Secret has the same keys and one for the certificate

#### Scenario: Not opened
- **WHEN** a managed plan is configured and an agent's policy does not name it
- **THEN** the agent sees `small` and `medium` as before

### Requirement: What a managed plan promises
A managed plan SHALL state its version of PostgreSQL, its size, the greatest size it grows to, the days of backups, the number of zones, the region and the residency. A Capacity of it SHALL be encrypted at rest, refuse a connection without TLS, have no public address, and be restorable to any time within the days of its backups, except the last 5 minutes.

#### Scenario: Without TLS
- **WHEN** a pod with a valid user connects without TLS
- **THEN** the connection is refused

#### Scenario: From outside
- **WHEN** the host is looked up and called from the public internet
- **THEN** there is no public address

#### Scenario: Restore
- **WHEN** rows are deleted and the platform restores to the minute before into a new Capacity
- **THEN** the rows are there

### Requirement: No password of an administrator leaves the cloud
The password of a managed database's administrator SHALL be made in the cloud or written there without being kept elsewhere: not in Terraform's state or plan, in GitLab, in Git, in a2p, in a log or in the namespace of an agent. Only the job of attachments SHALL be able to read it.

#### Scenario: Search
- **WHEN** a managed database was made, attached to, rotated and released
- **THEN** the password is in none of the states, plans, artifacts, logs, answers and records

### Requirement: The address of a managed postgresql
The host of a managed `postgresql` SHALL be known from its order and its placement, before it exists, and SHALL be the same during its whole life. When the provider gives it another one, the execution SHALL fail and say so.

#### Scenario: Before it exists
- **WHEN** the owner inspects a managed `postgresql` that is `provisioning`
- **THEN** `connection` has the host and the port that it has when it is `ready`

#### Scenario: Placement with a wrong domain
- **WHEN** the placement states another domain than the provider gives
- **THEN** the phase of the first database is `failed`, and the message names the member of the placement

### Requirement: A managed postgresql that does not work
A database that exists as its file says and that its provider reports as stopped, failed or full SHALL be `degraded`, not `ready`.

#### Scenario: Stopped by hand
- **WHEN** an administrator of the account stops the instance and the schedule has run
- **THEN** the phase is `degraded`

### Requirement: The end of a managed postgresql
The provider SHALL refuse to delete a managed database outside a release. A release SHALL leave what is needed to restore the last state for as many days as the plan keeps backups, say so in its merge request and in `remains`, and end when the instance is gone. What is left SHALL be removed after these days by the provider, not by a2p.

#### Scenario: Deleted by hand
- **WHEN** someone deletes the instance in the cloud's console
- **THEN** the cloud refuses because of the protection

#### Scenario: Brought back
- **WHEN** a Capacity was released by mistake 3 days ago and its plan keeps backups for 7
- **THEN** the platform can make a new one that has the rows written last, in the database `app`

#### Scenario: Removed while it is used
- **WHEN** a merge request that a2p did not make removes the file of a managed database that has an attachment
- **THEN** its plan fails, and when it is merged nothing is removed and the protection stays on

### Requirement: A restore stays with its owner
A managed `postgresql` SHALL be made from the backups of another only when a person wrote that into a merge request and both have the same owner. No request of an agent and no offering SHALL be able to ask for it.

#### Scenario: Backups of another agent
- **WHEN** a file names, as its source, a database that another agent had
- **THEN** the execution fails and nothing is made
