# catalog-access

## ADDED Requirements

### Requirement: Later connections in the catalog
The catalog SHALL list Capacities of every kind. One whose connection is neither a host with a port nor a Secret SHALL have no member `connection` in `v1`, whose schema knows those two forms. What it needs, as an access its service and its namespace, SHALL be in `depends_on` as for an attachment.

#### Scenario: Storage and access
- **WHEN** a reader lists the catalog while an agent has an `object-storage` and an `access` to it
- **THEN** the answer is valid against `v1`, both are in it without a connection, and the access depends on the storage and on the namespace
