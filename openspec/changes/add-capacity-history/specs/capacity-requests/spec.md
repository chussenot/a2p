# capacity-requests Specification

## MODIFIED Requirements

### Requirement: Traceable commits
Each commit SHALL have a conventional subject that names the action, the kind and the name, the agent as its author, or the administrator who asked for a release, and trailers with the Capacity, the action, the agent's name and id, the request's id and the two digests, which a release by an administrator does not have. The merge request SHALL carry the same record in its description, and SHALL ask GitLab to delete the branch once merged.

#### Scenario: Author of a change
- **WHEN** the owner reads the history of a Capacity's file on `main`
- **THEN** each commit names the agent, or the administrator, as its author, and its committer is the server's account, or the owner when GitLab rebased it
