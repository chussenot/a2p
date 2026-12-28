# run-plane

## ADDED Requirements

### Requirement: An agent cannot tell the engine
Two modules that make the same offering SHALL give an agent the same kinds, connections, phases and outcomes for the same requests, in `2027-01-01`. Where engines differ by nature, in how fast something is, how old evidence is and whether drift is corrected, the documentation SHALL say so.

#### Scenario: Same steps with each engine
- **WHEN** one sequence of requests is made for an offering of `terraform-aws` and for one of `crossplane-aws`
- **THEN** the answers after each step, once it was carried out, are equal, apart from times, names, addresses of merge requests and messages; the release of a storage that is not empty included

#### Scenario: Offering bound to another module
- **WHEN** the operator binds an offering to another module
- **THEN** new Capacities are made by it, existing ones stay with theirs, and an agent sees no difference between them
