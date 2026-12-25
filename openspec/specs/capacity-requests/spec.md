# capacity-requests Specification

## Purpose

How a request becomes exactly one merge request in GitLab, the only thing the server ever writes, and what happens when requests are repeated, compete or are cut off.

## Requirements

### Requirement: Only a branch and a merge request
The server SHALL write nothing but, per accepted request, one commit on one new branch and one merge request to `main` in the configured GitLab project. It SHALL NOT approve, merge, rebase, update, close or delete anything, write to Kubernetes, run Terraform, or change a checkout.

#### Scenario: Calls made for an accepted request
- **WHEN** a request is accepted
- **THEN** the only calls to GitLab that are not reads are one creation of a commit on a new branch and one creation of a merge request, repeated only while GitLab refuses it with 400, and Kubernetes received reads only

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
- **THEN** one branch is created, and its merge request by either server; the request that made the branch gets the receipt and the other the outcome of the scenario above

#### Scenario: Two merge requests of one branch
- **WHEN** two servers open the merge request of one branch at the same instant and GitLab makes two
- **THEN** the server reports and counts them as one change: the merged one, else the open one, else the first

#### Scenario: Old merge request opened again
- **WHEN** the owner reopens a merge request that is not the newest of its Capacity
- **THEN** it is the open change, for the agent that asked for it and for the refusals above, until it is closed or merged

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
An accepted write repeated with the same key, path and body bytes SHALL get the same status and the same body as the first time, and SHALL write nothing, for as long as GitLab keeps the merge request. The receipt SHALL hold only facts that do not change; the current state is read from the Capacity.

#### Scenario: Repeated request
- **WHEN** an agent repeats a request, before or after the merge request was merged or closed
- **THEN** the answer is 202 with an identical body, and there is still one merge request

#### Scenario: Request that was refused
- **WHEN** a request had an outcome that wrote nothing, and is repeated with the same key
- **THEN** it is evaluated again: a refusal does not use up its key

#### Scenario: Key reused for another request
- **WHEN** the key of an accepted request is used again with another operation, Capacity or body
- **THEN** the answer is 409 `idempotency_key_reused` and nothing is written

### Requirement: Interrupted writes are completed, not repeated
When the outcome of a write to GitLab is not known, or the commit exists and its merge request does not, the answer SHALL be 503 `outcome_unknown`, which asks to retry with the same key. When the branch of a request exists without its merge request, the next write on that Capacity SHALL first create that merge request from what the commit records.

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
- **THEN** the unfinished merge request is created and the outcome of the new request is that of a second change

### Requirement: Limit on open changes
An agent SHALL have at most as many open merge requests as its policy allows, 5 unless it says otherwise. A request beyond that SHALL have the outcome `too_many_changes`.

#### Scenario: Limit reached
- **WHEN** an agent with 5 open merge requests sends another request
- **THEN** the outcome is `too_many_changes` and nothing is written

#### Scenario: Two requests at the limit
- **WHEN** an agent with 4 open merge requests sends two requests at the same time to one server
- **THEN** one is accepted and the other has the outcome `too_many_changes`

### Requirement: Traceable commits
Each commit SHALL have a conventional subject that names the action, the kind and the name, the agent as its author, and trailers with the Capacity, the action, the agent and the two digests. The merge request SHALL carry the same record in its description, and SHALL ask GitLab to delete the branch once merged.

#### Scenario: Author of a change
- **WHEN** the owner reads the history of a Capacity's file on `main`
- **THEN** each commit names the agent as its author, and its committer is the server's account, or the owner when GitLab rebased it

### Requirement: The server trusts only its own records
The server SHALL read requests only from merge requests whose author is its own GitLab account and whose record is well-formed. It SHALL ignore the others. It SHALL open a merge request for a branch it finds without one only when the branch adds to `main` exactly the commit that its record describes: one commit, the one file of the Capacity, with the content of the record.

#### Scenario: Branch prepared by someone else
- **WHEN** a branch with the name of the next request has a well-formed record, and changes another file or has other parameters
- **THEN** no merge request is created and the answer is 502 with the code `upstream_refused`

#### Scenario: Merge request written by someone else
- **WHEN** another account opens a merge request whose description imitates a record
- **THEN** the server does not take it into account

### Requirement: Accepted requests return to GitHub
The owner SHALL have one command that merges GitLab's `main` into the checked-out branch and sends that branch to GitLab, from where the usual pull request brings it to GitHub. The command that sends GitHub's `main` to GitLab SHALL refuse, and name the first one, when GitLab has commits GitHub lacks.

#### Scenario: Both sides moved
- **WHEN** a request was merged in GitLab and a pull request on GitHub, and the owner runs the command and merges its result on GitHub
- **THEN** GitHub's `main` contains both, and sending it to GitLab is a fast-forward

#### Scenario: Nothing new
- **WHEN** the command is run twice
- **THEN** the second run changes nothing
