# capacity-execution Specification

## Purpose

What is recorded of how a Capacity was made and of each execution of a request, so that anyone can follow a request into its engine later, also after the engine has forgotten it.

## Requirements

### Requirement: The way a Capacity is made is recorded
When a request that creates a Capacity is accepted, the module that makes it and the format of its file SHALL be recorded in the same transaction. Delivery, observation, change, release and import SHALL use what was recorded, not what a new Capacity would get. It SHALL change only when a merged request wrote the file in another format.

#### Scenario: New format for new Capacities
- **WHEN** a module writes format 2 and a Capacity of format 1 is observed, or released
- **THEN** its file is read in format 1 at its former path, and it is not `drifted`

#### Scenario: Capacities from before the record
- **WHEN** a Capacity was recorded by the version before, also during a rollout and on the new schema
- **THEN** it has the module that made its kind then, and the format 1

#### Scenario: Found by an import
- **WHEN** an import records a Capacity that only `main` knows
- **THEN** its module and format are those of its file

#### Scenario: Found in a merge request only
- **WHEN** an import records an open, rejected or ended Capacity from its merge request
- **THEN** its module and format are those of the file that the merge request names, or those from before the record when it names none

### Requirement: The execution of a request is recorded
For every engine, a request SHALL have the execution that counts for it: the engine's id, the address when there is one, the revision it worked on, and when it began and ended, as far as the engine says. An execution SHALL count for a request only when its revision contains the request's commit. A time that the engine does not give SHALL be absent, not made up.

#### Scenario: Pipeline
- **WHEN** a pipeline applied a `namespace`
- **THEN** its request has the pipeline's number, address and commit, and the times of the job that applied

#### Scenario: Argo CD
- **WHEN** Argo CD synchronised the commit of a `redis` or of a `gitlab-group`
- **THEN** its request has the revision and the times of that operation

#### Scenario: Older execution
- **WHEN** the only execution there is worked on a revision without the request's commit
- **THEN** the request has none, and the phase is `provisioning` with the reason `awaiting_execution`

### Requirement: A repeated execution can be seen afterwards
The event that records the failure or the success of a request SHALL name the execution from which it was concluded, for every engine. Until a request has succeeded or was superseded, a newer execution SHALL take the place of the one it has; afterwards its execution SHALL stay, and only gets its end when that was not known yet. Progress and replacement SHALL NOT be events of their own.

#### Scenario: Other merges
- **WHEN** a Capacity is `ready` and ten requests of other agents are merged and executed
- **THEN** the execution of its request is the one it had, and its history has no new event

#### Scenario: Ready before the job has ended
- **WHEN** every resource matches while the job still runs, so that the request is `succeeded`, and the job ends afterwards
- **THEN** the request gets the end of that execution, without another event

#### Scenario: Job run again
- **WHEN** an apply failed and the owner runs a new pipeline that succeeds
- **THEN** the history has the failure with the first number and the success with the second, in this order

### Requirement: An administrator can follow a request into its engine
`a2p capacity show` SHALL give the module, the format and the execution of a request. What agents get SHALL NOT change.

#### Scenario: From the request to the pipeline
- **WHEN** an administrator shows a request that a pipeline executed
- **THEN** the output has the module, the pipeline's address and its commit

#### Scenario: Agent
- **WHEN** an agent inspects the same Capacity in either version and reads its history, after an execution was replaced
- **THEN** the answer has the members it had before, and so has its history
