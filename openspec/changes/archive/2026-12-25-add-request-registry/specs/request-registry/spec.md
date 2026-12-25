# request-registry Specification

## Purpose

The record of every accepted request: who made it, what it asks, what became of it in GitLab, and how it is brought to an end when a server, GitLab or the database fails in the middle.

## ADDED Requirements

### Requirement: A request is recorded before GitLab is asked
An accepted request SHALL be recorded with an id of its own, its Capacity, agent, actor, action, parameters, the parameters before, the version of the policy that allowed it, its correlation id and its times, in one transaction and before anything is written to GitLab. A request that is refused SHALL be recorded nowhere but in the log.

#### Scenario: Database fails
- **WHEN** the transaction cannot be committed
- **THEN** the answer is 503, and GitLab received no write

#### Scenario: Which policy allowed it
- **WHEN** the policy was changed after a request
- **THEN** the request still points at the version that allowed it

### Requirement: Accepted requests reach GitLab
A recorded request SHALL become a merge request without any further action of the agent, whichever server recorded it. While GitLab does not answer or refuses the server's credential, it SHALL be tried again, at growing intervals of at most 60 seconds, for as long as it takes.

#### Scenario: Server killed after recording
- **WHEN** the server is killed after the transaction and before any call to GitLab, and a server runs again
- **THEN** within 75 seconds of the end of the lease there is one branch and one merge request

#### Scenario: GitLab down
- **WHEN** GitLab stops answering after the request was recorded
- **THEN** the agent is answered 503 `outcome_unknown`, and the merge request exists within 75 seconds of GitLab's return

#### Scenario: Agent never returns
- **WHEN** the agent got 503 and never repeats its request
- **THEN** the merge request is made all the same

### Requirement: One request, one merge request
Whatever is interrupted, and however many servers try, a request SHALL have at most one branch, whose name contains the request's id, and one merge request. A server SHALL open the merge request only when the branch adds to `main` exactly the commit of the request.

#### Scenario: Answer lost
- **WHEN** GitLab made the branch, or the merge request, and its answer was lost
- **THEN** the next attempt finds it, makes no second one, and records its number

#### Scenario: Killed after GitLab accepted
- **WHEN** the server is killed after GitLab made the merge request and before the number was recorded
- **THEN** another attempt records that number

#### Scenario: Merged before it was recorded
- **WHEN** the same happens, and the owner merges the merge request, which deletes the branch, before another attempt
- **THEN** the request is `merged` with its number, its Capacity has its owner, and nothing was written again

#### Scenario: GitLab made two
- **WHEN** GitLab made two merge requests for the branch, and the owner closes one and merges the other
- **THEN** the request is `merged`

#### Scenario: Two servers
- **WHEN** two servers run while a request waits
- **THEN** one of them delivers it, and the other does not until the first one's lease has ended

#### Scenario: Branch altered
- **WHEN** someone added a commit to the branch before its merge request existed
- **THEN** no merge request is made, the request is `not_submitted` with the reason `branch_altered`, and the log has an error

### Requirement: A commit on main outranks a missing merge request
Before the server ends a request because GitLab has no usable branch or merge request, it SHALL look for the request's commit on `main`. When it is there the request SHALL be `merged`, and its Capacity SHALL keep its owner.

#### Scenario: GitLab filled from a bundle
- **WHEN** a creation was merged while no server ran, and GitLab was then built again from a copy of `main`, without merge requests
- **THEN** the request is `merged`, and its agent can inspect, change and release the Capacity

#### Scenario: Merge request opened by hand
- **WHEN** a person opens a merge request on the request's branch before the server does, and merges it
- **THEN** the request is `merged` and the server makes no other

#### Scenario: Commit of another merge request
- **WHEN** a commit on `main` has the trailer of a request, and came with a merge request of another branch
- **THEN** the request is delivered as if that commit was not there

### Requirement: No request stays undecided
A request SHALL be in one state: `queued`, `submitted`, `rejected`, `not_submitted`, `merged`, `succeeded`, `failed` or `superseded`. When GitLab refuses for good and nothing exists there, it SHALL become `not_submitted` with a reason, and free its key and its Capacity.

#### Scenario: File changed in between
- **WHEN** the owner changed the Capacity's file on `main` so that GitLab refuses the commit
- **THEN** the checks run once more, and the agent gets their outcome or a receipt

#### Scenario: Agent revoked in between
- **WHEN** a recorded request has no branch yet and its agent is suspended or revoked before the next attempt
- **THEN** it is `not_submitted` with the reason `agent_inactive`

#### Scenario: Refused for good
- **WHEN** GitLab refuses the merge request five times with 400
- **THEN** the request is `not_submitted` with the reason `gitlab_refused`, and the same key can be used for a new request

### Requirement: The owner's decision is recorded
The server SHALL notice a merge, a closure and a reopening within 30 seconds while GitLab answers, without a call for each request, and record who decided, when, and the commit on `main`. This SHALL work after any stop, however long. An older answer of GitLab SHALL NOT replace a newer one.

#### Scenario: Merged while no server ran
- **WHEN** merge requests were merged and closed while every server was stopped
- **THEN** each is `merged` or `rejected`, with the name of who decided, within 30 seconds of a server's start

#### Scenario: Branch and merge request gone
- **WHEN** the branch is deleted, or the project's merge requests are lost, after the decision was recorded
- **THEN** the record of the request is unchanged

#### Scenario: Reopened
- **WHEN** a closed merge request is reopened and nothing else took its place
- **THEN** its request is `submitted` again

#### Scenario: Reopened and merged unseen
- **WHEN** a closed creation is reopened and merged while no server ran
- **THEN** its request is `merged` and its agent owns the Capacity

#### Scenario: Merge request deleted
- **WHEN** the merge request of a `submitted` request no longer exists in a project that answers
- **THEN** the request is `rejected` with the reason `merge_request_gone`, and the agent can make a new one

#### Scenario: Reopened after the name was given away
- **WHEN** a closed creation is reopened after another agent requested the name
- **THEN** the other agent stays the owner, an event `request.conflict` is recorded, and the log has an error

#### Scenario: Reopened after the name was given back
- **WHEN** a closed creation is reopened, or merged, after another agent had the name and its release was merged
- **THEN** its agent owns the Capacity, and the other agent can neither change nor release it

#### Scenario: Merged against a newer creation
- **WHEN** a closed creation is reopened and merged while a newer one for the name is open, and the newer one is then closed or not submitted
- **THEN** the agent of the merged one owns the Capacity

#### Scenario: Some calls refused
- **WHEN** GitLab refuses one of the calls that a page of decisions needs, each time
- **THEN** the decisions before it are recorded, and the next round goes on from there

### Requirement: Ownership by agent id
A Capacity SHALL belong to the id of the agent that requested it, as recorded in the database at that time. Ownership SHALL NOT be derived from a file, a branch, a commit, a merge request or a field of a request, except by an administrator's import of what the database lacks. Every query for an agent SHALL be limited to that id.

#### Scenario: Agent renamed
- **WHEN** an agent is renamed
- **THEN** it still inspects, changes and releases its Capacities, and an agent that takes the former name does not

#### Scenario: Record altered in GitLab
- **WHEN** someone edits the description of a merge request, or the owner in a file on `main`, to name another agent
- **THEN** the owner is unchanged

#### Scenario: File of another agent
- **WHEN** the file of a Capacity on `main` has the id of another agent than its owner
- **THEN** a change and a release by either of them are `not_found`, and nothing is written, until the file has the owner's id again

#### Scenario: Name used again
- **WHEN** a Capacity was released and another agent requests its name
- **THEN** each agent sees its own Capacity only

### Requirement: What GitLab knows can be taken over
`a2p registry import` SHALL list the Capacities and requests that GitLab has and the database lacks, and with `--apply` record them all or none, by an administrator. It SHALL first bring the requests that exist to their state in GitLab, let a Capacity live again whose file is on `main`, and change nothing else that exists. A second run SHALL find nothing.

#### Scenario: Upgrade
- **WHEN** Capacities were requested with the former server, and the import is applied
- **THEN** their agents can inspect, change and release them

#### Scenario: After a restore
- **WHEN** a backup is restored that is older than some requests, and the import is applied
- **THEN** those requests are recorded with their agent, and new requests for their names are refused as before

#### Scenario: Key used after the backup
- **WHEN** a request made after the backup is repeated with its key, once the import was applied
- **THEN** the answer is its receipt, and nothing is written

#### Scenario: Database and merge requests both lost
- **WHEN** a Capacity is on `main` and neither the database nor a merge request knows it
- **THEN** the import records it with the owner that its commit names

#### Scenario: Merged, then changed again, after the backup
- **WHEN** a request that is `submitted` in the backup was merged since and another one was opened for the same Capacity
- **THEN** the import records the merge and the new request

#### Scenario: File put back on main
- **WHEN** a Capacity ended because its file was taken off `main` by hand, the file was put back, and the import is applied
- **THEN** its former owner can inspect, change and release it, unless another agent has the name since

#### Scenario: File of another agent than the living owner
- **WHEN** the file on `main` names another agent than the living owner in the database, and the last commit there with a record names the same one
- **THEN** the import makes that agent the owner, once the living one has no open request; when the file and the record disagree, or the file cannot be read, the import gives it to nobody, and names it

#### Scenario: File from before the registry
- **WHEN** the file on `main` has a name and no id, and the last request that brought the file or removed it has an id
- **THEN** the import gives the Capacity to nobody by that name, takes it from nobody, and names it unless the living owner has that name

#### Scenario: Agent newer than the backup
- **WHEN** a record names an agent id that the database lacks
- **THEN** that agent exists again with that id, `suspended`, without a credential, and cannot be reactivated before it has a profile and a policy

#### Scenario: Import while a server delivers
- **WHEN** a server makes the merge request of a request after the import read the merge requests
- **THEN** the request stays `submitted` and its Capacity lives

#### Scenario: Commit put on the server's branch
- **WHEN** somebody added a commit that names another agent to the branch of a request, or put it in the place of the server's, while the file still names the agent of the request, and it was merged
- **THEN** the import gives the Capacity to nobody else, and names it when the registry lacks the request

#### Scenario: Commit and file put on the server's branch
- **WHEN** the file that was merged names another agent too
- **THEN** nobody can use the Capacity while the registry has the request, and the import names it; after the loss of the database it is that agent's, since the owner of the platform merged it

#### Scenario: Agent renamed before the merge request
- **WHEN** an agent was renamed after its commit was made and before its merge request was
- **THEN** the import records the request

#### Scenario: Name that two agents had
- **WHEN** a record without an id names an agent whose name another one had before, and the administrator did not say which of them it is
- **THEN** the import stops, records nothing, and names that other agent; once told, it takes the record for the agent with the given id

#### Scenario: Record with impossible parameters
- **WHEN** a record has parameters that its kind does not have, or of another type
- **THEN** the import leaves it out, names it, and records the others
