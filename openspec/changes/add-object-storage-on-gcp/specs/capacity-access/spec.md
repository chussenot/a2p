# capacity-access

## MODIFIED Requirements

### Requirement: An access is no more than its role
With an access, a workload SHALL NOT be able to change the configuration of the service, to give access to anyone, or to reach another resource. What a writer deletes or overwrites SHALL be recoverable by the platform for the time that the plan states.

#### Scenario: Attempts of a writer
- **WHEN** a workload with `read-write` tries to change the bucket's policy, to delete a version, to list another bucket or to make a role
- **THEN** each is refused by the cloud, except that on Google Cloud a version can be deleted, and is then kept as the plan states

#### Scenario: Deleted by a writer
- **WHEN** a writer deletes an object with all its versions, where the cloud allows it
- **THEN** the platform can bring it back during the days that the plan states

#### Scenario: Role lowered
- **WHEN** a change from `read-write` to `read-only` is merged and applied
- **THEN** writes are refused after the time that the documentation states

## ADDED Requirements

### Requirement: An identity is one workload of one trust domain
A grant SHALL be for the ServiceAccount of one cluster, or of clusters that trust each other by design. Where a cloud gives the same identity to the same names in several clusters, those clusters SHALL belong to one placement's trust domain, and the documentation SHALL say so.

#### Scenario: Same names in a foreign cluster
- **WHEN** a cluster that the placement does not trust has the same namespace and ServiceAccount
- **THEN** its pods are refused

### Requirement: An identity that the cloud cannot take is refused
Where a cloud limits the length of an identity, an access whose namespace and ServiceAccount have longer names SHALL be refused before a grant is made, with the reason, and the documentation SHALL state the limit.

#### Scenario: Longest names
- **WHEN** an access on Google Cloud, for a pool of its own, names a namespace of 40 characters and a ServiceAccount of 63
- **THEN** there is no grant, and the message names the limit of 127 characters
