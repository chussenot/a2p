# capacity-api Specification

## MODIFIED Requirements

### Requirement: Operations
Under the endpoint its profile declares, the server SHALL offer: `GET /kinds`, `GET /capacities`, `POST /capacities`, `GET /capacities/{id}`, `GET /capacities/{id}/history`, `PUT /capacities/{id}` and `POST /capacities/{id}/release`. Another path SHALL be answered with 404 and another method on a known path with 405.

#### Scenario: Unknown method
- **WHEN** an agent sends `DELETE /capacities/namespace.team-a`
- **THEN** the answer is 405 with an `Allow` header, and nothing is written

#### Scenario: Client of the former operations
- **WHEN** a client validates the answers of the former operations against the schemas it had
- **THEN** they are valid: no answer has a field it does not know
