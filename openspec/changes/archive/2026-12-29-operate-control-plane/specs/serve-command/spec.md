# serve-command

## ADDED Requirements

### Requirement: Whether agents can be served
The server SHALL answer `GET /servez`, without authentication, with 200 while it can read and write its database, and with 503 otherwise or while it stops, whatever GitLab and Kubernetes do. The answer SHALL have no detail.

#### Scenario: GitLab away
- **WHEN** GitLab does not answer and the database does
- **THEN** `/servez` answers 200 and `/readyz` 503

#### Scenario: Database away
- **WHEN** the database does not answer
- **THEN** `/servez` answers 503
