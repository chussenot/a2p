# agent-access

## MODIFIED Requirements

### Requirement: GitLab limits the server
The server's GitLab account SHALL be a Developer of the project of requests and a Reporter of the one with the pipelines, no more. Its token SHALL be limited to the project of requests, with these permissions only: read the repository, commits, merge requests, pipelines, jobs and their artifacts, create commits, create merge requests. `main` SHALL accept pushes and merges from Maintainers only. The server SHALL make no search in GitLab, so that its account needs no exemption from a limit.

#### Scenario: Agents that wait
- **WHEN** agents read Capacities 61 times within a minute
- **THEN** each read is answered, although GitLab allows other accounts 30 searches a minute

#### Scenario: The server's token is used to merge or approve
- **WHEN** the server's token is used to merge, approve, update or close a merge request, to delete a branch, or to commit to `main`
- **THEN** GitLab answers 403

#### Scenario: Stolen token
- **WHEN** a reader asks what the token allows beyond the server's own use
- **THEN** the documentation says that it can commit to unprotected branches and open merge requests, that jobs which its account starts run no code from them, and that a commit on another person's branch runs with an identity that only reads the local cluster once that person starts a job there

#### Scenario: Project of the pipelines
- **WHEN** the server's token is used to read or change a file of the project with the pipelines
- **THEN** GitLab answers 403 or 404
