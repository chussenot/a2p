# serve-command

## MODIFIED Requirements

### Requirement: Health and readiness
`GET /healthz` SHALL answer 200 while the process serves. `GET /readyz` SHALL answer 200 when the database, GitLab and every cluster of the configuration accept the server's credentials, and 503 otherwise, naming the one that does not: the cluster of the server as `kubernetes`, another one as `kubernetes/` and its name. Neither needs authentication, and the result of a check SHALL be reused for 5 seconds.

#### Scenario: Database is down
- **WHEN** the database does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `database` as `unavailable`, and both answer 200 once it is back, without a restart

#### Scenario: GitLab is down
- **WHEN** GitLab does not answer
- **THEN** `/healthz` answers 200 and `/readyz` 503 with `gitlab` as `unavailable`

#### Scenario: Another cluster is down
- **WHEN** a cluster that the configuration lists does not answer
- **THEN** `/readyz` answers 503 with that cluster as `unavailable` and `kubernetes` as `ok`, and `/servez` answers 200
