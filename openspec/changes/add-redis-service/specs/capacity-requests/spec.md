# capacity-requests Specification

## MODIFIED Requirements

### Requirement: One open change per Capacity
The server SHALL refuse a new change of a Capacity that has an open one with the outcome `change_in_progress`. The database SHALL let one of two requests that compete be recorded, whatever server they reached. The branch SHALL be `a2p/<kind>/<name>/<request id>`. A stored state of the open change SHALL be checked against GitLab before it is the reason of a refusal; the refusals of `capacity-attachment` rest on the registry, as that specification says.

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
