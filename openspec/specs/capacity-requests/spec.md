# capacity-requests Specification

## Purpose

How a request becomes exactly one merge request in GitLab, the only thing the server ever writes, and what happens when requests are repeated, compete or are cut off.

## Requirements

### Requirement: Only a branch and a merge request
Outside its database, the server SHALL write nothing but, per accepted request, one commit on one new branch and one merge request to `main` in the configured GitLab project. It SHALL NOT approve, merge, rebase, update, close or delete anything, write to Kubernetes, run Terraform, or change a checkout.

#### Scenario: Calls made for an accepted request
- **WHEN** a request is accepted
- **THEN** the only calls to GitLab that are not reads are one creation of a commit on a new branch and one creation of a merge request, repeated only while GitLab refuses them or their answer is lost, and Kubernetes received reads only

#### Scenario: Merge request left to the owner
- **WHEN** the merge request exists
- **THEN** it stays open until someone other than the server merges or closes it

### Requirement: One file per Capacity
The commit SHALL create, change or delete the one file of the Capacity and no other. Requests for different Capacities SHALL therefore never edit the same file.

#### Scenario: Two Capacities requested at once
- **WHEN** two agents request two different names at the same time and the owner merges both
- **THEN** neither merge request conflicts with the other

### Requirement: One open change per Capacity
The server SHALL refuse a new change of a Capacity that has an open one with the outcome `change_in_progress`. The database SHALL let one of two requests that compete be recorded, whatever server they reached. The branch SHALL be `a2p/<kind>/<name>/<request id>`. A stored state of an open change SHALL be checked against GitLab before it is the reason of a refusal; the refusals of `capacity-attachment` rest on the registry, as that specification says.

#### Scenario: Second change while one is open
- **WHEN** a Capacity has an open merge request and another key asks for a change
- **THEN** the outcome is `change_in_progress` and names the open merge request, or `name_unavailable` when another agent asks to create it

#### Scenario: Two servers at the same time
- **WHEN** two requests for the same Capacity both find no open change
- **THEN** one is recorded and gets the receipt, there is one branch, and the other has the outcome of the scenario above

#### Scenario: Two merge requests of one branch
- **WHEN** GitLab has two merge requests for the branch of one request
- **THEN** they count as one: the merged one, else the open one, else the one with the lower number

#### Scenario: Merged a moment ago
- **WHEN** the owner merged the open change and the agent asks for the next one at once
- **THEN** it is accepted, although no server had noticed the merge yet

#### Scenario: Merged while another agent asks for the name
- **WHEN** a creation is merged after another agent's request for that name read GitLab and before it was recorded
- **THEN** the other agent gets `name_unavailable`, and the owner of the merged creation keeps the Capacity

#### Scenario: Same key twice at once
- **WHEN** an agent repeats a request while the first call is still being checked
- **THEN** both calls lead to one request, and neither gets `change_in_progress`

#### Scenario: Old merge request opened again
- **WHEN** the owner reopens a merge request that is not the newest of its Capacity
- **THEN** it is the open change, for the agent that asked for it and for the refusals above, until it is closed or merged

#### Scenario: After a closed change
- **WHEN** the previous merge request was closed and its branch still exists
- **THEN** a new request gets a new branch, and the old one is left as it is

### Requirement: Idempotency key
Every write SHALL carry an `Idempotency-Key` of 22 to 255 printable ASCII characters. The server SHALL record a digest of the key with the agent's id, and a digest of the request, in the database, and in the commit and the merge request, from which they can be recovered. It SHALL NOT record the key itself.

#### Scenario: Missing key
- **WHEN** a write has no key, or one that is too short
- **THEN** the answer is 400 `invalid_request` and nothing is written

#### Scenario: Same key from two agents
- **WHEN** two agents use the same key
- **THEN** the two requests are independent

### Requirement: Replay
An accepted write repeated with the same key, path and body bytes SHALL get the same status and the same receipt as the first time, and SHALL write nothing, without a limit of time and whether or not GitLab still has the merge request. The receipt SHALL hold only facts that do not change; the current state is read from the Capacity. The envelope SHALL name the version that the repeating call negotiated, and a kind later than that version does not exist for it.

#### Scenario: Repeated request
- **WHEN** an agent repeats a request, before or after the merge request was merged or closed
- **THEN** the answer is 202 with an identical receipt, and there is still one merge request

#### Scenario: Request that was refused
- **WHEN** a request had an outcome that wrote nothing, and is repeated with the same key
- **THEN** it is evaluated again: a refusal does not use up its key

#### Scenario: Key reused for another request
- **WHEN** the key of an accepted request is used again with another operation, Capacity or body
- **THEN** the answer is 409 `idempotency_key_reused` and nothing is written

#### Scenario: Repeated under another version
- **WHEN** a request for a namespace is repeated after the agent's profile went from `2026-12-24` to `2026-12-25`
- **THEN** the receipt is the same and the envelope names `2026-12-25`

#### Scenario: Repeated once the kind is hidden
- **WHEN** a request for a `redis` is repeated after the agent's profile went back to `2026-12-24` only
- **THEN** the answer is the one for a kind that does not exist, and nothing is written

### Requirement: Interrupted writes are completed, not repeated
When a recorded request has no merge request yet at the end of the call, the answer SHALL be 503 `outcome_unknown`, which asks to retry with the same key. The server SHALL complete it from the database (`request-registry`). A retry meanwhile SHALL help to complete it, and never start another.

#### Scenario: Cut off after the commit
- **WHEN** the connection to GitLab fails after the branch was created and the agent retries with the same key
- **THEN** the merge request is created for the existing branch, the answer is the receipt, and there is one branch and one merge request

#### Scenario: GitLab does not see its new branch yet
- **WHEN** GitLab refuses the merge request with 400 because its list of branches is older than the branch
- **THEN** the server asks again for about 8 seconds, which repeats nothing since GitLab made nothing, and answers 503 `outcome_unknown` only after that

#### Scenario: Limit reached meanwhile
- **WHEN** the agent's other requests reached the limit on open changes before it retries
- **THEN** the unfinished merge request is still created and the answer is its receipt

#### Scenario: File changed between the check and the commit
- **WHEN** the owner merges a request between the server's check and its commit, and GitLab refuses the commit
- **THEN** the checks are run once more and their outcome is the answer

#### Scenario: Another request finds the unfinished one
- **WHEN** another key asks for a change of the same Capacity in that state
- **THEN** the outcome of the new request is that of a second change, and the unfinished one is completed on its own

### Requirement: Limit on open changes
An agent SHALL have at most as many requests that are `queued` or `submitted` as its policy allows, 5 unless it says otherwise. A request beyond that SHALL have the outcome `too_many_changes`.

#### Scenario: Limit reached
- **WHEN** an agent with 5 open merge requests sends another request
- **THEN** the outcome is `too_many_changes` and nothing is written

#### Scenario: Two requests at the limit
- **WHEN** an agent with 4 open merge requests sends two requests at the same time, to one server or to two
- **THEN** one is accepted and the other has the outcome `too_many_changes`

### Requirement: Traceable commits
Each commit SHALL have a conventional subject that names the action, the kind and the name, the agent as its author, or the administrator who asked for a release, and trailers with the Capacity, the action, the agent's name and id, the request's id and the two digests, which a release by an administrator does not have. The merge request SHALL carry the same record in its description, and SHALL ask GitLab to delete the branch once merged.

#### Scenario: Author of a change
- **WHEN** the owner reads the history of a Capacity's file on `main`
- **THEN** each commit names the agent, or the administrator, as its author, and its committer is the server's account, or the owner when GitLab rebased it

### Requirement: The server trusts only its own records
The server SHALL read what was requested and by whom from the database only. From GitLab it SHALL take the state of the merge requests of its own account, found by the number or the branch it recorded. It SHALL open a merge request for a branch it finds without one only when the branch adds to `main` exactly the commit that the request describes: one commit, the one file of the Capacity, with the content of the request.

#### Scenario: Branch prepared by someone else
- **WHEN** the branch of a request changes another file or has other parameters
- **THEN** no merge request is created, the request is `not_submitted`, and the answer is 502 with the code `upstream_refused`

#### Scenario: Merge request written by someone else
- **WHEN** another account opens a merge request whose description imitates a record
- **THEN** the server does not take it into account
