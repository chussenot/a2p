# agent-access Specification

## ADDED Requirements

### Requirement: Credentials of services stay in the cluster
A credential of a service SHALL exist in two places only: the service, and the Secret in the namespace of the agent. The server SHALL have no right to read a Secret and SHALL never hold such a credential. The repository, the registry, the events, the answers and the logs SHALL have the name of the Secret and of its keys, and no password, alone or in an address.

#### Scenario: Search after use
- **WHEN** an attachment was made, rotated and released, and its passwords are searched in every file and commit of the GitLab project, every row of the database, every answer the agent got, every log line of the server, the logs of the jobs and the Application of the attachment
- **THEN** they are found nowhere

#### Scenario: The server's token
- **WHEN** the server's Kubernetes token is used to read the Secret of an attachment
- **THEN** the Kubernetes API answers 403

### Requirement: A policy lists the values an agent may use
For a parameter with listed values, a policy SHALL be able to list those the agent may use. A value that the kind lists and the policy does not SHALL have the outcome `limit_exceeded`, with the allowed values. A policy that has no list for a parameter SHALL allow all of the kind's. A policy with an empty list, with a value that the kind does not list, or with a list for a parameter without listed values SHALL be refused when it is set.

#### Scenario: Plan not allowed
- **WHEN** an agent whose policy lists the plan `small` for `redis` requests the plan `medium`
- **THEN** the outcome is `limit_exceeded`, its message states `small`, and nothing is written

#### Scenario: Policy that cannot be set
- **WHEN** an administrator sets a policy with `"plan": []`, with the plan `huge`, or with values for `rotation`
- **THEN** the command exits with 1, names the fault, and the policy in force does not change

#### Scenario: No list
- **WHEN** an agent whose policy names `redis` without values requests the plan `medium`
- **THEN** the request is accepted
