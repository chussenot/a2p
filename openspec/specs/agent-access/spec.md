# agent-access Specification

## Purpose

Who an agent is, which Capacity it may ask for and touch, and how little the server itself is able to do, so that a fault in the server cannot provision anything.

## Requirements

### Requirement: The agent matches its profile
The registry SHALL bind each agent to the address of its UCP profile. A request whose `UCP-Agent` header names another profile SHALL be refused with 403 `forbidden`.

#### Scenario: Another agent's profile
- **WHEN** an agent authenticates with its token and names the profile of another
- **THEN** the answer is 403 and that profile is not fetched

### Requirement: Policy per agent
An agent SHALL be able to request only the kinds that the version of its policy in force at that request names, within its limits. For any other kind, existing or not, the answer SHALL be 403 `forbidden`. A value outside the range of the kind SHALL have the outcome `invalid_parameters`, and one above the limit of the policy `limit_exceeded`, with the limit.

#### Scenario: Kind not allowed
- **WHEN** an agent requests a kind that its policy does not name
- **THEN** the answer is 403 and nothing is written on its behalf

#### Scenario: Value above the limit
- **WHEN** an agent limited to 1000 millicores requests 2000, in a request or in a change
- **THEN** the outcome is `limit_exceeded`, its message states 1000, and nothing is written

#### Scenario: Release after a policy was reduced
- **WHEN** an agent releases a Capacity it owns whose kind its policy no longer names
- **THEN** the release is accepted

### Requirement: Ownership
The agent that requested a Capacity SHALL be its owner, recorded by its id in the database; the file repeats it for people. Only the owner SHALL be able to inspect, change or release it over HTTP; an administrator can inspect and release it from the command line (`capacity-history`), and a reader can read it in the catalog (`catalog-access`). For any other agent the outcome SHALL be `not_found`, except that a request for a name in use has the outcome `name_unavailable`.

#### Scenario: Another agent inspects or releases
- **WHEN** an agent inspects, changes or releases a Capacity of another
- **THEN** the outcome is `not_found`, the same as for an id that does not exist

#### Scenario: Ownership after a release
- **WHEN** a Capacity is `released` and another agent requests the same name
- **THEN** the request is accepted and that agent is the owner

#### Scenario: Taken off main by hand
- **WHEN** the owner of the platform reverted the creation on `main`, its resources are gone, and an agent requests the name
- **THEN** the request is accepted and that agent is the owner

#### Scenario: Reader
- **WHEN** a reader lists the catalog
- **THEN** it reads the Capacities of every agent, and can inspect, change or release none with the agents' operations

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

### Requirement: Kubernetes limits the server
The server's identity in Kubernetes SHALL have the verb `get` only, on the kinds of resource it observes, and no access to Secrets.

#### Scenario: The server's token is used to write or read a Secret
- **WHEN** the server's Kubernetes token is used to create, change or delete anything, or to read a Secret
- **THEN** the Kubernetes API answers 403

### Requirement: Secrets stay out of git, logs and answers
Tokens SHALL be read from files the configuration names, at each use, so that a rotation needs no restart. No token, idempotency key or `Authorization` header SHALL appear in a log line, an answer, a commit, a merge request or an error.

#### Scenario: Rotation
- **WHEN** a token file is replaced while the server runs
- **THEN** the next call uses the new token

#### Scenario: Failed upstream call
- **WHEN** a call to GitLab fails
- **THEN** the log line has the method, the path without its query, and the status, and no header

### Requirement: Input cannot act on GitLab
Free text from an agent SHALL be limited to letters, digits, spaces and `,.()'_-`, and SHALL reach GitLab only as a JSON string. No value from an agent SHALL be able to form a quick action, a mention, a path, a trailer or another file.

#### Scenario: Quick action in a description
- **WHEN** a parameter contains `/merge`, a line break, a backquote or `@`
- **THEN** the outcome is `invalid_parameters` and nothing is written

### Requirement: Audit trail
Every write, accepted or refused, SHALL produce one log line with the time, the request id, the agent, the action, the Capacity, the outcome and the merge request if there is one. Together with the commits this SHALL say who asked for what, and GitLab who accepted it.

#### Scenario: Refused request
- **WHEN** a request is refused by the policy
- **THEN** a log line names the agent, the Capacity and the outcome `forbidden` or `limit_exceeded`

### Requirement: Agents are authenticated by the registry
Every operation of the capability on Capacity SHALL require `Authorization: Bearer <token>`. The token SHALL be that of a credential in the registry that has neither ended nor been revoked, found by its SHA-256 digest and compared in constant time. The catalog of `catalog-access` has its own tokens and its own errors.

#### Scenario: Missing or unknown token
- **WHEN** a request has no token, or one that matches no valid credential
- **THEN** the answer is 401 `unauthorized` with `WWW-Authenticate: Bearer`, and neither GitLab nor Kubernetes was called

#### Scenario: Agent suspended
- **WHEN** the credential is valid and its agent is suspended
- **THEN** the answer is 403 `forbidden`, and neither GitLab nor Kubernetes was called

#### Scenario: Registry not answering
- **WHEN** the database does not answer
- **THEN** the answer is 503 `upstream_unavailable`, whatever the token

### Requirement: Credentials of services stay in the cluster
A credential of a service SHALL exist in two places only: the service, and the Secret in the namespace of the agent. The server SHALL have no right to read a Secret and SHALL never hold such a credential. The repository, the registry, the events, the answers and the logs SHALL have the name of the Secret and of its keys, and no password, alone or in an address.

#### Scenario: Search after use
- **WHEN** an attachment was made, rotated and released, and its passwords are searched in every file and commit of the GitLab project, every row of the database, every answer the agent got, every log line of the server, the logs of the jobs and the Application of the attachment
- **THEN** they are found nowhere

#### Scenario: The server's token
- **WHEN** the server's Kubernetes token is used to read the Secret of an attachment
- **THEN** the Kubernetes API answers 403

### Requirement: A policy lists the values an agent may use
For a parameter with listed values, a policy SHALL be able to list those the agent may use. A value that the kind lists and the policy does not SHALL have the outcome `limit_exceeded`, with the allowed values. Without a list, all values in the code of a2p are allowed, and none that a configuration added. An empty list, a list for a parameter without listed values, and a value that cannot be a name SHALL be refused when the policy is set.

#### Scenario: Plan not allowed
- **WHEN** an agent whose policy lists the plan `small` for `redis` requests the plan `medium`
- **THEN** the outcome is `limit_exceeded`, its message states `small`, and nothing is written

#### Scenario: Policy that cannot be set
- **WHEN** an administrator sets a policy with `"plan": []`, with the plan `Huge!`, or with values for `rotation`
- **THEN** the command exits with 1, names the fault, and the policy in force does not change

#### Scenario: No list
- **WHEN** an agent whose policy names `redis` without values requests the plan `medium`
- **THEN** the request is accepted

#### Scenario: Plan of the configuration, no list
- **WHEN** an agent whose policy names `redis` without values requests the declared plan `tiny`
- **THEN** the outcome is `limit_exceeded`, and `tiny` is not in the agent's kinds

### Requirement: A policy opens placements
A policy SHALL be able to list placements. One without that list SHALL have `local` only, and one with an empty list SHALL be refused when it is set. An agent SHALL NOT get a Capacity in a placement that its policy does not list, whatever the configuration offers. The command that sets a policy SHALL print the placements it opens.

#### Scenario: Placement added to the configuration
- **WHEN** a placement and an offering in it are added to the configuration, and no policy is changed
- **THEN** no agent can request a Capacity there, and no agent sees a new plan

#### Scenario: Name that nobody declared
- **WHEN** a policy lists the placement `locla`
- **THEN** it opens nothing, and the output of the command has the name

### Requirement: Limit on the number of Capacities
A policy SHALL be able to state, per kind, the most Capacities an agent can have at a time, counting each that has not ended. A request for one more SHALL have the outcome `limit_exceeded`, with the limit in its message. Two requests at the same time SHALL NOT exceed it together. A lower limit SHALL end nothing that exists.

#### Scenario: One too many
- **WHEN** an agent with a limit of 3 `postgresql` has 2 that are `ready` and 1 that is `requested`, and requests another
- **THEN** the outcome is `limit_exceeded` and nothing is written

#### Scenario: Two at once
- **WHEN** an agent with room for one sends two requests to two servers
- **THEN** one is accepted

#### Scenario: Limit lowered
- **WHEN** the limit is set below what the agent has
- **THEN** its Capacities stay, can be changed and released, and no new one is accepted
