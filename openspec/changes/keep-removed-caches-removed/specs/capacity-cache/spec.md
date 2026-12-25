# Delta: capacity-cache

## ADDED Requirements

### Requirement: A release of a cache is not undone
While the Application of a cache is being deleted, the cluster SHALL refuse to create the namespace of that cache, whoever asks. Other caches and other namespaces SHALL NOT be affected. While the API server cannot read the Applications, it SHALL refuse nothing.

#### Scenario: Argo CD repairs what it is deleting
- **WHEN** a synchronization of a cache's Application runs, and is retried, while that Application is being deleted
- **THEN** the namespace is not made again, the Application goes, and the phase becomes `released`

#### Scenario: Another cache meanwhile
- **WHEN** another cache is requested while one is being deleted
- **THEN** its namespace is created
