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

#### Scenario: Bucket that went and was made again
- **WHEN** the bucket of a storage was deleted, and somebody else made one of its name in a project of their own, open to everyone
- **THEN** neither the storage nor an access to it is `ready`, and Terraform changes nothing of that bucket, also when the storage is released

### Requirement: What an engine takes over is stated
An engine that takes over what has a name can write the id and the owner of its file on a storage in the project of the placement, which then counts as that of the file. The documentation SHALL say so, and what to look at before a file that a2p did not write is merged.

#### Scenario: File with the id of another Capacity
- **WHEN** a file for Crossplane that a2p did not write has the name and the id of a bucket that Terraform made for another owner
- **THEN** the storage is not `ready` as long as the bucket has the labels of that owner, and Crossplane replaces them

### Requirement: Another role replaces the former one
When the role of an access changes, it SHALL NOT be `ready` as long as the rights of the former role exist.

There is one exception: Crossplane knows the former grant only by its object. When the cluster is lost before that object is gone, the new cluster has no trace of it, and the access is `ready` with the rights of both roles. The documentation SHALL say how an administrator finds and removes them after such a loss.

#### Scenario: Former grant that stays
- **WHEN** a change from `read-write` to `read-only` was applied, and the cloud still has the grant to write
- **THEN** the phase is not `ready`, and a release waits for both to be gone

#### Scenario: Change that was stopped
- **WHEN** Terraform stopped between the new grant and the removal of the former one, and its state is lost
- **THEN** the next job takes over the grant of the former role and replaces it, in whatever order the cloud lists the two

#### Scenario: Cluster lost during the change
- **WHEN** the cluster of Crossplane was lost while both grants were there, and a new one was built from `main`
- **THEN** the comparison of the rights on each bucket with `main`, as documented, shows the former one
