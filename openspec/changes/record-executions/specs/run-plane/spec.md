# run-plane

## ADDED Requirements

### Requirement: A module reads every format it ever wrote
A module SHALL number the formats of its files and read every one it ever wrote. The control plane SHALL say which one a new file has. A change that gives other bytes for the same Capacity SHALL be a new format. An existing file SHALL NOT be rewritten because a newer format exists. A file SHALL be read as the format its path and content show, and refused when it is none.

#### Scenario: File of a former format
- **WHEN** a test module that has the formats 1 and 2 reads a file of format 1
- **THEN** it finds the same Capacity with the format 1, and renders the same bytes for it

### Requirement: A living Capacity has its module
At the start, a2p SHALL check that the registry has the module of every living Capacity and that this module reads its format. Otherwise it SHALL exit with 1 and state the module, the format and how many Capacities need it.

#### Scenario: Module left out
- **WHEN** a `gitlab-group` is living and the server is started without the module `crossplane` and its kinds
- **THEN** it exits with 1, names `crossplane` and the number of its Capacities, and has not opened its port

#### Scenario: Nothing left
- **WHEN** the last Capacity of a module was released and the module is left out with its kinds
- **THEN** the server starts

### Requirement: A server works on what it can read
A server SHALL take a delivery or an observation only of a Capacity whose module and format its registry has. It SHALL leave the others as they are, for a server that can. What agents read of such a Capacity SHALL be what was last recorded. A change or a release of it SHALL be answered with 503 `upstream_unavailable` and a time to try again, and change nothing.

#### Scenario: Two servers of different versions
- **WHEN** a newer server accepted a Capacity in a format that an older one, which runs beside it, does not have
- **THEN** the older one neither delivers nor observes it, its phase does not change by the older one, the newer one brings it to `ready`, and a release that reaches the older one is answered with 503 and accepted by the newer one
