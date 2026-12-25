# audit-trail Specification

## ADDED Requirements

### Requirement: Requests are recorded as events
The acceptance of a request, each write to GitLab that succeeded, a failure to write when its class changes, the end as `not_submitted`, and each decision seen in GitLab SHALL be an event that names the request, the Capacity, the agent, the correlation id and the branch, commit or merge request concerned. A decision SHALL name the GitLab user who took it as its actor.

#### Scenario: From intent to merge
- **WHEN** a request was accepted, delivered and merged
- **THEN** its events are `request.accepted` by the agent, `request.branch_created` and `request.submitted` by the server, and `request.merged` by the GitLab user, in that order

#### Scenario: GitLab down for an hour
- **WHEN** a request is tried again for an hour without success
- **THEN** there is one event for the failure and not one per attempt
