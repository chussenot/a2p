# control-plane-operation Specification

## Purpose

What whoever operates a2p can rely on: what it says of itself, which alerts wake somebody and where they lead, and that neither the loss of one server, an old credential nor a restore stops agents or loses a Capacity.

## Requirements

### Requirement: Metrics
The server SHALL offer metrics on an address apart from that of agents, when the configuration has one: requests and refusals, Capacities by kind, module, placement and phase, the age of the oldest in each phase, of the oldest delivery, observation and evidence, calls to other systems, and the time until each of its credentials ends. No metric SHALL have the name of an agent or a Capacity.

#### Scenario: Stuck Capacity
- **WHEN** a Capacity has been `provisioning` for an hour
- **THEN** the metrics give the age of the oldest `provisioning` one of its module and placement as an hour

#### Scenario: Names
- **WHEN** the metrics are read while agents with Capacities exist
- **THEN** no name or id of an agent, a Capacity or a request is in them

#### Scenario: Asked by an agent
- **WHEN** `/metrics` is requested at the address of agents
- **THEN** the answer is 404

### Requirement: Alerts lead to a page
For each way in which a2p stops doing its work without failing, there SHALL be an alert whose text names a page of the documentation: deliveries, observations, evidence, stuck Capacities, ending credentials. Each rule SHALL be tested with a series that fires it and one that does not.

#### Scenario: GitLab away
- **WHEN** GitLab has not answered for 11 minutes and a delivery waits
- **THEN** the alert about deliveries fires, and it ends when GitLab is back

### Requirement: Losing one server is not noticed
With two servers, the end of one SHALL lose no accepted request and SHALL interrupt service for agents for at most 5 seconds. While GitLab or Kubernetes does not answer, servers SHALL serve what the database has, repeat receipts and keep what was accepted; a new request that has to be checked against them gets 503, as `capacity-api` says.

#### Scenario: Killed under load
- **WHEN** one of two servers is killed while agents send requests with keys and repeat those that failed
- **THEN** each key has one request and one merge request, and no Capacity is observed later than 60 seconds after its lease

#### Scenario: GitLab away
- **WHEN** GitLab does not answer for 10 minutes
- **THEN** agents list and inspect their Capacities, a repeated request gets its receipt, a new one gets 503, and what was accepted before is delivered afterwards

#### Scenario: New version
- **WHEN** a new version without a migration is rolled out under load
- **THEN** no request fails

### Requirement: Credentials are renewed before they end
The credentials that a2p uses for other systems SHALL be renewed by the platform before they end, without a restart and without the loss of an accepted request. While the new one is on its way, for at most 2 minutes, new requests can be refused, each with a time to try again. Only the job that renews a credential SHALL have the right to do so. A renewal that fails SHALL be seen at least 7 days before the credential ends, and at once when the former one is already refused.

#### Scenario: Rotation under load
- **WHEN** the GitLab token is renewed while requests are delivered
- **THEN** each accepted request gets its merge request, new ones are refused for at most 2 minutes with a time to try again, and the former token is refused at once

### Requirement: A backup is worth its restore
The database SHALL be backed up on a schedule to a place that its loss does not touch, and a scenario SHALL restore the latest one and run the import. The result SHALL have the same agents, policies, Capacities and owners, but for what the documentation says a restore cannot know.

#### Scenario: Rehearsal
- **WHEN** the database is lost after requests that are newer than the last backup, and both steps are done
- **THEN** every Capacity of `main` has its owner, and an agent can change and release its own
