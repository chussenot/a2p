# capacity-observation Specification

## Purpose

How a2p knows the state of every Capacity without being asked, how it shares that work between servers, and how it says how old its knowledge is.

## Requirements

### Requirement: Every living Capacity is observed
The servers SHALL observe each Capacity that has not ended, whether or not an agent asks: every 5 seconds after a change, at growing intervals of at most 60 seconds, and at once when a decision on its request is noticed. They SHALL only read from GitLab and Kubernetes.

#### Scenario: Nobody asks
- **WHEN** a request is merged and no agent sends anything
- **THEN** its Capacity is recorded as `ready` with the time, once the provider is done

#### Scenario: Degraded overnight
- **WHEN** a `ready` Capacity stops working for 5 minutes and recovers, without a read
- **THEN** both transitions are recorded with their times

### Requirement: Reads cost no upstream call
An inspection and a list SHALL be answered from the database alone, for the Capacities of the calling agent only. The catalog of `catalog-access` SHALL be answered from the database alone too, for the Capacities of every agent, to a reader only.

#### Scenario: Agents that wait
- **WHEN** agents read Capacities 200 times within a minute
- **THEN** each read is answered, and neither GitLab nor Kubernetes received a call because of them

#### Scenario: Merged creation in a list
- **WHEN** a creation was merged and its Capacity was not observed since
- **THEN** a list still has it

#### Scenario: GitLab restarts
- **WHEN** GitLab does not answer for one minute
- **THEN** an inspection still gives the last state and its time

#### Scenario: Reader that waits
- **WHEN** a reader lists the catalog 200 times within a minute
- **THEN** each read is answered, and neither GitLab nor Kubernetes received a call because of them

### Requirement: Age is visible
An inspected Capacity SHALL carry the time at which its evidence was read from the system that owns the fact. When a living Capacity was not observed for 3 minutes, its phase SHALL be `unknown` with the reason `observation_stale`. When the evidence itself is older than its placement allows, the phase SHALL be `unknown` with the reason `evidence_stale`. In both cases the conditions that rest on it are `Unknown`, with their last status and time in the message.

#### Scenario: Long absence of GitLab
- **WHEN** GitLab has not answered for more than 3 minutes
- **THEN** the phase of a Capacity that was `ready` is `unknown` with the reason `observation_stale`, and it is `ready` again within 60 seconds of GitLab's return

#### Scenario: Evidence too old
- **WHEN** a2p observes a Capacity whose newest evidence is 27 hours old, and its placement allows 26
- **THEN** the phase is `unknown` with the reason `evidence_stale`, and `observed_at` is the time of that evidence

#### Scenario: Evidence within its age
- **WHEN** the newest evidence is 3 hours old, its placement allows 26, and everything matches
- **THEN** the phase is `ready`, and `observed_at` says 3 hours ago

### Requirement: Servers share the work
At one time, one server SHALL observe a Capacity. The work of a server that stopped SHALL be taken over within 60 seconds. An observation that ended late SHALL NOT replace a newer one.

#### Scenario: Two servers, one killed
- **WHEN** one of two servers is killed while it observes
- **THEN** the other observes its Capacities within 60 seconds after the lease, and no transition is recorded twice

#### Scenario: Late result
- **WHEN** a server is paused longer than its lease and then goes on
- **THEN** what it read is dropped, also when no other server observed the Capacity

### Requirement: A merge is visible at once
When the merge of a request is recorded, the phase SHALL in the same transaction no longer be the one of before the merge: `provisioning`, or `releasing` for a release, with the reason `awaiting_execution`, unless an observation has seen what was merged already. What was last seen of the parameters and the resources SHALL stay, with its time.

#### Scenario: Merged, not observed yet
- **WHEN** the merge of a change is recorded for a `ready` Capacity, and no observation succeeds afterwards
- **THEN** an inspection gives the change as `merged` and the phase `provisioning` with the reason `awaiting_execution`, never `ready`

#### Scenario: Observed before the merge was noticed
- **WHEN** an observation found a Capacity `ready` with the merged parameters before the merge was recorded
- **THEN** the phase stays `ready`, and no transition is recorded

#### Scenario: Merge recorded during a read
- **WHEN** the merge of a change is recorded while an inspection reads the Capacity
- **THEN** the answer is the state of before or that of after, never a mix of both

#### Scenario: Merge recorded by an import
- **WHEN** an import records the merge of a change for a `ready` Capacity
- **THEN** its phase is `provisioning` until it is observed

#### Scenario: Next observation after a projection
- **WHEN** a Capacity is observed for the first time after a merge
- **THEN** the events give what differs from what was last seen, not from what was concluded from the merge

### Requirement: Failures do not erase knowledge
An observation that cannot be completed because GitLab or the database does not answer SHALL leave the former one in place and be tried again at growing intervals of at most 60 seconds.

#### Scenario: GitLab down
- **WHEN** GitLab is down during several observations
- **THEN** no transition is recorded, and the parameters and resources stay as last seen

#### Scenario: Project out of sight
- **WHEN** GitLab answers 404 for the file, the merge request and `main` itself
- **THEN** the observation has failed, and the former one keeps its time

#### Scenario: Kubernetes is silent
- **WHEN** Kubernetes accepts connections and does not answer
- **THEN** an observation waits for one call only

### Requirement: Requests are concluded from evidence
A merged request SHALL become `succeeded` only when an observation that started after its merge found the Capacity `ready`, or `released` for a release, and `failed` when it found it `failed`. A failed one SHALL become `succeeded` when the evidence does. The execution SHALL be recorded as `capacity-execution` says, whatever the engine.

#### Scenario: Terraform applied in part
- **WHEN** the pipeline fails after it made one of the resources
- **THEN** the request is `failed` with the reason `partially_applied` and the pipeline's number, and `succeeded` after the owner ran it again

#### Scenario: Merge is not success
- **WHEN** a request is merged and Argo CD has not compared the commit yet
- **THEN** the request stays `merged`

#### Scenario: Opened again and observed first
- **WHEN** a request that was rejected is opened again and merged, and an observation sees the result before the merge is recorded
- **THEN** no other request is concluded on it, the Capacity does not end, and no change by hand is recorded

### Requirement: A Capacity ends only on evidence
A Capacity SHALL end when its creation was rejected or was never submitted, or when an observation found it `released` that started when no request for it was `queued` or `submitted`. The phase that an ended Capacity shows SHALL be that of its end.

#### Scenario: Rejected
- **WHEN** the merge request of a creation is closed
- **THEN** the phase is `rejected`, and the name can be requested by another agent

#### Scenario: Release executed before its merge was noticed
- **WHEN** a release is merged and executed while no server follows the merge requests, and the Capacity is observed first
- **THEN** it ends only after the merge was recorded, and its release is `succeeded`

#### Scenario: Taken off main by hand
- **WHEN** the owner reverts the creation on `main` and the provider removes the resources
- **THEN** the Capacity ends as `released`, and the name can be requested again

#### Scenario: Place taken without a look
- **WHEN** a Capacity ends since the creation of another one was opened again or merged
- **THEN** its phase is `released` with the reason `place_taken`, `Applied` and `Available` are `Unknown`, and no request of it becomes `succeeded`

#### Scenario: Name found free, and GitLab away since
- **WHEN** a Capacity ends since another agent asks for its name, and no file or resource of it is left
- **THEN** its phase is `released` at once, before any other observation, and a release of it answers `already_released`

#### Scenario: Opened again after another owner had the name
- **WHEN** the last commit of the file came with a request of a later owner of the name, and a former request is opened again and closed
- **THEN** the former Capacity ends again at the next observation

#### Scenario: Merged during the observation
- **WHEN** a creation is merged between the read of its request and that of its file, or the reverse
- **THEN** the Capacity does not end and no `released` is recorded

### Requirement: The database is not the authority
A difference between the database and GitLab or Kubernetes SHALL be settled by the next observation in favour of the latter. No write to GitLab SHALL be decided from a stored observation alone.

#### Scenario: File changed by the owner
- **WHEN** the owner changes the parameters on `main` by hand
- **THEN** the next observation shows those parameters, and an event says that `main` changed without a request
