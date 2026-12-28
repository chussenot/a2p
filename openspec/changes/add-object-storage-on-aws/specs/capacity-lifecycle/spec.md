# capacity-lifecycle

## MODIFIED Requirements

### Requirement: Identity of a Capacity
A Capacity SHALL be identified by `<kind>.<name>`. The kind is one the server supports. The name SHALL match `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`. Every resource made for it, except inside a namespace of its own, SHALL have a name that contains `a2p-<prefix of its kind>-<name>`, and SHALL name its owner: with the annotation `a2p.chussenot.github.io/owner` in Kubernetes, with a tag or a label in a cloud where the resource can have one.

#### Scenario: Valid identity
- **WHEN** an agent requests the kind `namespace` with the name `team-a`
- **THEN** the Capacity's id is `namespace.team-a` and its namespace is named `a2p-ns-team-a`

#### Scenario: Name that is not allowed
- **WHEN** a request has the name `Team_A`, `-a`, `a-`, an empty name or one of 41 characters
- **THEN** the outcome is `invalid_parameters` and nothing is written

#### Scenario: Resource in a cloud
- **WHEN** an `object-storage` named `stems` is made on AWS
- **THEN** its bucket has a name that begins with `a2p-os-stems-`, and tags with the Capacity and the id of its owner
