# cloud-placement

## ADDED Requirements

### Requirement: Grants are limited by the cloud
Where the identity that applies can give rights on a resource, the cloud SHALL limit which roles it can give, and the identity SHALL NOT be able to take that limit away. What a cloud cannot limit SHALL be stated in the documentation with how it is noticed instead.

#### Scenario: Another role
- **WHEN** the identity that applies on Google Cloud gives `storage.admin` on a bucket, or removes the condition from its own binding
- **THEN** the cloud refuses

#### Scenario: Name that is not a2p's
- **WHEN** the identity that applies makes a bucket whose name is not one of a2p
- **THEN** the cloud refuses, or an alert names the bucket and the pipeline

### Requirement: Clouds are told apart where they differ
What differs between providers in what an agent can rely on SHALL be in the description of the plan: interface, time that deleted data is kept, region. It SHALL NOT be hidden behind a common word, nor made equal by the lowest that both can do.

#### Scenario: Comparison
- **WHEN** the plans of both clouds are read side by side
- **THEN** each difference that the scenarios of both clouds measured is stated in one of them

### Requirement: A name proves nothing
Where names of storage are those of all accounts or projects of a provider, a storage SHALL count as that of a Capacity only when it is in the account or project of its placement and has the id and the owner of the Capacity. One that is elsewhere, or has others, SHALL NOT be `ready`, and SHALL NOT get an access.

#### Scenario: Bucket that was there first
- **WHEN** somebody reads a merge request, and makes a bucket of that name in a project of their own, open to everyone, before the merge
- **THEN** the storage is `degraded` or `failed`, never `ready`, and no engine gives a grant on that bucket

### Requirement: Another role replaces the former one
When the role of an access changes, it SHALL NOT be `ready` as long as the rights of the former role exist.

#### Scenario: Former grant that stays
- **WHEN** a change from `read-write` to `read-only` was applied, and the cloud still has the grant to write
- **THEN** the phase is not `ready`, and a release waits for both to be gone
