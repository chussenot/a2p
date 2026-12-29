# capacity-offerings

## ADDED Requirements

### Requirement: A placement can be in another cluster
The configuration SHALL be able to list further clusters, each with an address, an authority and the file of a token that needs no right but `get`, and a placement SHALL be able to name one. What is made in the placement SHALL be observed in that cluster only, and its silence SHALL touch no Capacity of another one. The namespace of an attachment or of an access SHALL be in the cluster of the placement of its service.

#### Scenario: One cluster is silent
- **WHEN** the cluster of one placement does not answer
- **THEN** its Capacities are `unknown`, and those of the other cluster are observed as before

#### Scenario: Namespace in the other cluster
- **WHEN** an agent attaches a `redis` of one cluster to its namespace in another
- **THEN** the outcome is `invalid_parameters` at `$.parameters.namespace`, and nothing is recorded or written

#### Scenario: Cluster that is not in the list
- **WHEN** a placement names a cluster that the configuration does not list, or `local` names one
- **THEN** the server exits with 1 and names the placement

## MODIFIED Requirements

### Requirement: Placements are declared
The configuration SHALL be able to declare placements, each with a name, a provider among `kubernetes`, `aws` and `gcp`, an environment, for a cloud an account, a region and a residency, and what each engine needs to know of the place. `local`, the cluster of the server, SHALL always exist. A placement SHALL hold no credential, and one of the provider `kubernetes` SHALL be in the cluster of the server or in the one that it names. A declaration that is not complete, or that has an unknown member, SHALL prevent the start.

#### Scenario: Cloud without a region
- **WHEN** a placement of the provider `aws` has no region
- **THEN** the server exits with 1 and names the placement and the member

#### Scenario: Nothing declared
- **WHEN** the configuration has neither placements nor offerings
- **THEN** the server offers what the version before offered, in `local`

### Requirement: The name of a placement stands for one place
The server SHALL record provider, cluster, account and region of a placement with the first Capacity in it, and SHALL NOT start when the configuration gives the name to another place. A server that runs with such a configuration already SHALL observe nothing in that placement, and SHALL write nothing.

#### Scenario: Name used for another account
- **WHEN** the account of a placement that was used is changed in the configuration, though all its Capacities ended
- **THEN** the server exits with 1 and names the placement

#### Scenario: Name used for another cluster
- **WHEN** a placement that was used names another cluster, or none any more
- **THEN** the server exits with 1 and names the placement

#### Scenario: Server with the former configuration
- **WHEN** a placement gets another cluster before its first Capacity, and a server that still has the former one runs beside a newer one
- **THEN** it calls nothing that the newer one made there `released`, and answers a write with 503
