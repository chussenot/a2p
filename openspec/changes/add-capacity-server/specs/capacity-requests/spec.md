# Spec Delta

## Purpose

How a request becomes exactly one merge request in GitLab, the only thing the server ever writes, and what happens when requests are repeated, compete or are cut off.

## ADDED Requirements

### Requirement: Only a branch and a merge request
The server SHALL write nothing but, per accepted request, one commit on one new branch and one merge request to `main` in the configured GitLab project. It SHALL NOT approve, merge, rebase, update, close or delete anything, write to Kubernetes, run Terraform, or change a checkout.

#### Scenario: Calls made for an accepted request
- **WHEN** a request is accepted
- **THEN** the only calls to GitLab that are not reads are one creation of a commit on a new branch and one creation of a merge request, and Kubernetes received reads only

#### Scenario: Merge request left to the owner
- **WHEN** the merge request exists
- **THEN** it stays open until someone other than the server merges or closes it

### Requirement: One file per Capacity
The commit SHALL create, change or delete the one file of the Capacity and no other. Requests for different Capacities SHALL therefore never edit the same file.

#### Scenario: Two Capacities requested at once
- **WHEN** two agents request two different names at the same time and the owner merges both
- **THEN** neither merge request conflicts with the other

### Requirement: One open change per Capacity
The server SHALL refuse a new change of a Capacity that has an open one with the outcome `change_in_progress`. The branch SHALL be `a2p/<kind>/<name>/<n>`, where n is one more than the highest n of the Capacity's merge requests, so that of two requests that compete, GitLab lets one create the branch.

#### Scenario: Second change while one is open
- **WHEN** a Capacity has an open merge request and another key asks for a change
- **THEN** the outcome is `change_in_progress` and names the open merge request, or `name_unavailable` when another agent asks to create it

#### Scenario: Two servers at the same time
- **WHEN** two requests for the same Capacity both find no open change
- **THEN** one branch is created, one request gets a receipt and the other the outcome of the scenario above

#### Scenario: After a closed change
- **WHEN** the previous merge request was closed and its branch still exists
- **THEN** a new request gets a new branch, and the old one is left as it is

### Requirement: Idempotency key
Every write SHALL carry an `Idempotency-Key` of 22 to 255 printable ASCII characters. The server SHALL record a digest of the agent and the key, and a digest of the request, in the commit and in the merge request. It SHALL NOT record the key itself.

#### Scenario: Missing key
- **WHEN** a write has no key, or one that is too short
- **THEN** the answer is 400 `invalid_request` and nothing is written

#### Scenario: Same key from two agents
- **WHEN** two agents use the same key
- **THEN** the two requests are independent

### Requirement: Replay
A write repeated with the same key and the same request SHALL get the same status and the same body as the first time, and SHALL write nothing, for as long as GitLab keeps the merge request. The receipt SHALL hold only facts that do not change; the current state is read from the Capacity.

#### Scenario: Repeated request
- **WHEN** an agent repeats a request, before or after the merge request was merged or closed
- **THEN** the answer is 202 with an identical body, and there is still one merge request

#### Scenario: Key reused for another request
- **WHEN** a key is used again with another operation, Capacity or parameters
- **THEN** the answer is 409 `idempotency_key_reused` and nothing is written

### Requirement: Interrupted writes are completed, not repeated
When the outcome of a write to GitLab is not known, the answer SHALL be 503 `outcome_unknown`, which asks to retry with the same key. When the branch of a request exists without its merge request, the next write on that Capacity SHALL first create that merge request from what the commit records.

#### Scenario: Cut off after the commit
- **WHEN** the connection to GitLab fails after the branch was created and the agent retries with the same key
- **THEN** the merge request is created for the existing branch, the answer is the receipt, and there is one branch and one merge request

#### Scenario: Another request finds the unfinished one
- **WHEN** another key asks for a change of the same Capacity in that state
- **THEN** the unfinished merge request is created and the outcome of the new request is that of a second change

### Requirement: Limit on open changes
An agent SHALL have at most as many open merge requests as its policy allows, 5 unless it says otherwise. A request beyond that SHALL have the outcome `too_many_changes`.

#### Scenario: Limit reached
- **WHEN** an agent with 5 open merge requests sends another request
- **THEN** the outcome is `too_many_changes` and nothing is written

### Requirement: Traceable commits
Each commit SHALL have a conventional subject that names the action, the kind and the name, the agent as its author, and trailers with the Capacity, the action, the agent and the two digests. The merge request SHALL carry the same record in its description, and SHALL ask GitLab to delete the branch once merged.

#### Scenario: Author of a change
- **WHEN** the owner reads the history of a Capacity's file on `main`
- **THEN** each commit names the agent that asked for it, and the server's account as the committer

### Requirement: The server trusts only its own records
The server SHALL read requests only from merge requests whose author is its own GitLab account and whose record is well-formed. It SHALL ignore the others.

#### Scenario: Merge request written by someone else
- **WHEN** another account opens a merge request whose description imitates a record
- **THEN** the server does not take it into account
