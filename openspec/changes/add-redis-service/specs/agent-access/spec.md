# agent-access Specification

## ADDED Requirements

### Requirement: Credentials of services stay in the cluster
A credential of a service SHALL exist in two places only: the service, and the Secret in the namespace of the agent. The server SHALL have no right to read a Secret and SHALL never hold such a credential. The repository, the registry, the events, the answers and the logs SHALL have the name of the Secret and of its keys, and no value.

#### Scenario: Search after use
- **WHEN** an attachment was made, rotated and released, and its passwords are searched in every file and commit of the GitLab project, every row of the database, every answer the agent got and every log line of the server
- **THEN** they are found nowhere

#### Scenario: The server's token
- **WHEN** the server's Kubernetes token is used to read the Secret of an attachment
- **THEN** the Kubernetes API answers 403

### Requirement: A policy lists the values an agent may use
For a parameter with listed values, a policy SHALL be able to list those the agent may use. A value that the kind lists and the policy does not SHALL have the outcome `limit_exceeded`, with the allowed values. A policy that lists none for a parameter SHALL allow all of the kind's.

#### Scenario: Plan not allowed
- **WHEN** an agent whose policy lists the plan `small` for `redis` requests the plan `medium`
- **THEN** the outcome is `limit_exceeded`, its message states `small`, and nothing is written

#### Scenario: No list
- **WHEN** an agent whose policy names `redis` without values requests the plan `medium`
- **THEN** the request is accepted
