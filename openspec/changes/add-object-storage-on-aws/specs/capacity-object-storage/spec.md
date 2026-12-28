# capacity-object-storage

## ADDED Requirements

### Requirement: What object storage promises
Whatever the provider and the engine, an `object-storage` SHALL be a place for objects that is empty at first, encrypted at rest, refuses unencrypted connections, cannot be read or listed by the public, and keeps former versions of objects for the time its plan states. The description of the plan SHALL state the interface, that time, the region and that there is no other backup.

#### Scenario: New storage
- **WHEN** an `object-storage` is `ready`
- **THEN** a request without credentials to list it or to read an object is refused, one with a granted identity over plain HTTP too, and an object that was overwritten can be read in its former version by the platform

#### Scenario: Not offered
- **WHEN** no offering of the kind is configured, or none in a placement of the agent
- **THEN** the kind is not in the agent's list, and a request for it is refused as for a kind outside the policy

### Requirement: Parameters of an object storage
The kind `object-storage` SHALL belong to `2027-01-01`, be used through `access`, and have one required, immutable parameter, `plan`. No parameter SHALL name a provider, an account, a region, a key or a policy.

#### Scenario: Longest name
- **WHEN** an agent requests a storage whose name has 40 characters
- **THEN** it becomes `ready`, and its connection has the name of the bucket

#### Scenario: Region asked for
- **WHEN** a request has the parameter `region` or `encryption`
- **THEN** the outcome is `invalid_parameters` and nothing is written

### Requirement: Connection of an object storage
The connection SHALL state the interface that a client library needs, `s3` or `gcs`, the name of the bucket and its region, and no credential. It SHALL be the same from the acceptance on.

#### Scenario: On AWS
- **WHEN** the owner inspects an `object-storage` made on AWS
- **THEN** the interface is `s3`, and the attributes are `bucket` and `region`

### Requirement: Evidence for a ready object storage
An `object-storage` SHALL be `ready` only when the bucket exists and its encryption, versioning, expiry and access block are as its file states. When one of them differs, the phase SHALL be `drifted`.

#### Scenario: Public access opened by hand
- **WHEN** someone turns the block of public access off
- **THEN** the phase is `drifted` once new evidence was made, or the engine has closed it again, and never `ready` with the block off in the newest evidence

### Requirement: A release loses no object
A release SHALL NOT delete objects or versions. While there are some, the provider SHALL refuse the deletion, the phase SHALL be `failed` with the reason `release_failed` and a message that says that the storage is not empty, and its protection and its expiry SHALL stay in force. The merge request of a release SHALL say so, and how a storage gets empty. The release SHALL end by itself once it is.

#### Scenario: Not empty
- **WHEN** a release of a storage with one object is merged
- **THEN** the object is still there, public access is still blocked, former versions still expire, and the message says that the storage is not empty

#### Scenario: Emptied afterwards
- **WHEN** the last object, version and delete marker are gone, by the expiry or by an administrator, and the engine works on it again
- **THEN** it is `released`

#### Scenario: Granted
- **WHEN** the owner releases a storage that an `access` names
- **THEN** the outcome is `in_use`

### Requirement: A storage never has the data of a former one
A new `object-storage` SHALL be empty, also when it has the name of one that was released, by the same agent or another, and whatever became of the former bucket.

#### Scenario: Same name again
- **WHEN** a storage was released, its bucket was left behind by a fault, and an agent requests the same name
- **THEN** the new storage has another bucket, and is empty

#### Scenario: Name taken in another account
- **WHEN** somebody made a bucket with the name from the open merge request in an account of their own
- **THEN** the execution fails with a message, the storage is never `ready`, and no access to that bucket is given
