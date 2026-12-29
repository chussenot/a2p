# agent-access

## MODIFIED Requirements

### Requirement: GitLab limits the server
The server's GitLab account SHALL be a Developer of the project of requests, no more. Its token SHALL be limited to the project of requests, with only these permissions: read the repository, commits, merge requests, pipelines, jobs and their artifacts, create commits, create merge requests. `main` and `pipelines`, the branch that defines the jobs, SHALL accept pushes and merges from Maintainers only. The server SHALL make no search in GitLab: its account has no exemption from a limit.

#### Scenario: Agents that wait
- **WHEN** agents read Capacities 61 times within a minute
- **THEN** each read is answered, although GitLab allows other accounts 30 searches a minute

#### Scenario: The server's token is used to merge or approve
- **WHEN** the server's token is used to merge, approve, update or close a merge request, to delete a branch, or to commit to `main`
- **THEN** GitLab answers 403

#### Scenario: Stolen token
- **WHEN** a reader asks what the token allows beyond the server's own use
- **THEN** the documentation says that it can commit to unprotected branches and open merge requests, that jobs which its account starts run no code from them, and that a commit on another person's branch runs with an identity that only reads the local cluster once that person starts a job there

#### Scenario: Definition of the jobs
- **WHEN** the server's token is used to commit to the branch `pipelines`
- **THEN** GitLab refuses it
