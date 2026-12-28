# capacity-offerings

## ADDED Requirements

### Requirement: A placement can be in another cluster
A placement SHALL be able to name another cluster than the one of the server, with a token that can only `get`. What is observed there SHALL be read from that cluster only, and its silence SHALL touch no Capacity of another one. An attachment or an access SHALL name a namespace of the cluster where its service can be reached; otherwise the outcome SHALL be that of a namespace that cannot be used.

#### Scenario: One cluster is silent
- **WHEN** the cluster of one placement does not answer
- **THEN** its Capacities are `unknown`, and those of the other cluster are observed as before

#### Scenario: Namespace in the other cluster
- **WHEN** an agent attaches a `redis` of one cluster to its namespace in another
- **THEN** the outcome is `invalid_parameters` at `$.parameters.namespace`, and nothing is written

## MODIFIED Requirements

### Requirement: Placements are declared
The configuration SHALL be able to declare placements, each with a name, a provider among `kubernetes`, `aws` and `gcp`, an environment, for a cloud an account, a region and a residency, and what each engine needs to know of the place. `local`, the cluster of the server, SHALL always exist. A placement SHALL hold no credential, and one of the provider `kubernetes` SHALL be in the cluster of the server or in one that it names, with a token that can only `get`. A declaration that is not complete, or that has an unknown member, SHALL prevent the start.

#### Scenario: Cloud without a region
- **WHEN** a placement of the provider `aws` has no region
- **THEN** the server exits with 1 and names the placement and the member

#### Scenario: Nothing declared
- **WHEN** the configuration has neither placements nor offerings
- **THEN** the server offers what the version before offered, in `local`
