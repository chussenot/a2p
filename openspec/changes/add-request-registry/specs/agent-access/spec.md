# agent-access Specification

## MODIFIED Requirements

### Requirement: Ownership
The agent that requested a Capacity SHALL be its owner, recorded by its id in the database; the file repeats it for people. Only the owner SHALL be able to inspect, change or release it. For any other agent the outcome SHALL be `not_found`, except that a request for a name in use has the outcome `name_unavailable`.

#### Scenario: Another agent inspects or releases
- **WHEN** an agent inspects, changes or releases a Capacity of another
- **THEN** the outcome is `not_found`, the same as for an id that does not exist

#### Scenario: Ownership after a release
- **WHEN** a Capacity is `released` and another agent requests the same name
- **THEN** the request is accepted and that agent is the owner

#### Scenario: Taken off main by hand
- **WHEN** the owner of the platform reverted the creation on `main`, its resources are gone, and an agent requests the name
- **THEN** the request is accepted and that agent is the owner

### Requirement: GitLab limits the server
The server's GitLab account SHALL be a member of the one project with the role Developer, and its token SHALL be a fine-grained one with these permissions only: read the repository, commits, merge requests, pipelines and jobs, create commits, create merge requests. `main` SHALL accept pushes and merges from Maintainers only. The server SHALL make no search in GitLab, so that its account needs no exemption from a limit.

#### Scenario: Agents that wait
- **WHEN** agents read Capacities 61 times within a minute
- **THEN** each read is answered, although GitLab allows other accounts 30 searches a minute

#### Scenario: The server's token is used to merge or approve
- **WHEN** the server's token is used to merge, approve, update or close a merge request, to delete a branch, or to commit to `main`
- **THEN** GitLab answers 403

#### Scenario: Stolen token
- **WHEN** a reader asks what the token allows beyond the server's own use
- **THEN** the documentation says that it can commit to unprotected branches and thereby run a job on the plan runner, which can read but not write
