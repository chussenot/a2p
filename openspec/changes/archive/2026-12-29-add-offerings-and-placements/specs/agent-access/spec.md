# agent-access

## ADDED Requirements

### Requirement: A policy opens placements
A policy SHALL be able to list placements. One without that list SHALL have `local` only, and one with an empty list SHALL be refused when it is set. An agent SHALL NOT get a Capacity in a placement that its policy does not list, whatever the configuration offers. The command that sets a policy SHALL print the placements it opens.

#### Scenario: Placement added to the configuration
- **WHEN** a placement and an offering in it are added to the configuration, and no policy is changed
- **THEN** no agent can request a Capacity there, and no agent sees a new plan

#### Scenario: Name that nobody declared
- **WHEN** a policy lists the placement `locla`
- **THEN** it opens nothing, and the output of the command has the name

## MODIFIED Requirements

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
