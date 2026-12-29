# capacity-object-storage

## ADDED Requirements

### Requirement: An interface is part of the plan
Storage with another interface SHALL be another plan, never the same plan in another place: an agent whose program speaks one interface SHALL NOT get the other. A plan of the interface `gcs` SHALL state the days that Google keeps what was deleted, and that a client for S3 cannot be used.

#### Scenario: Both interfaces offered
- **WHEN** an agent may use a plan on AWS and one on GCP
- **THEN** the description of each states its interface, and the connection of a Capacity has the one of its plan

#### Scenario: One plan, two interfaces
- **WHEN** an offering lists placements of two providers whose storage has different interfaces
- **THEN** the server exits with 1 and names the offering

### Requirement: A name that the provider refuses
When the provider of the plan refuses names that a2p takes elsewhere, a request with such a name SHALL be refused with the reason, and nothing SHALL be recorded. The description of the plan SHALL say which names these are.

#### Scenario: Name of Google
- **WHEN** an agent requests a storage named `my-google-files` of a plan on GCP
- **THEN** the outcome is `invalid_parameters` for `$.name`, and there is no merge request

#### Scenario: Same name in another cloud
- **WHEN** it requests one of this name of a plan on AWS
- **THEN** it is accepted

### Requirement: What the provider keeps after a release
When a provider keeps deleted storage for a time, the merge request of the release and the released Capacity SHALL say so, with the days.

#### Scenario: Soft delete
- **WHEN** a storage on GCP with 7 days of soft delete is released
- **THEN** the merge request says that Google keeps it for 7 days, and the phase is `released` once the bucket is deleted

### Requirement: No file turns recovery off
On Google Cloud, former versions SHALL be kept for 1 to 365 days and what was deleted for 7 to 90. Where Google takes another value, the engine SHALL refuse it itself, whoever wrote the file.

#### Scenario: File written by hand
- **WHEN** a file on `main` that a2p did not write says 0 days for one of the two
- **THEN** the engine makes and changes nothing
