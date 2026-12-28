# production-readiness

## ADDED Requirements

### Requirement: Readiness is a record of evidence
The documentation SHALL have a record of what production needs: isolation, recovery, credentials, observation, quotas, upgrades, cost, audit, security, support. Each line SHALL have evidence with its date, commit and environment, or say that it was not shown. The project SHALL NOT be called ready for production, for a cloud or in general, while a line for it was not shown and not accepted by the owner in writing.

#### Scenario: Proven on kind only
- **WHEN** a line has evidence from the local cluster only
- **THEN** the record says *not shown*, and names that evidence as what it is

### Requirement: Trust domains do not reach each other
Two trust domains SHALL have no execution identity, state, runner, cluster or account in common. For each pair of means named in the design, an attempt from one domain to act in the other SHALL be refused by the cloud, GitLab or the cluster, not by a2p's code.

#### Scenario: Runner of development
- **WHEN** a job on a runner of development asks for the role that applies in production
- **THEN** the cloud refuses, and the attempt is in its audit log

### Requirement: Every cost has an owner
Each cloud resource made for a Capacity SHALL be found in the cost report of its account or project by its owner, its Capacity and its placement, under the names that the company's tools expect.

#### Scenario: Report
- **WHEN** the report of a period is grouped by owner
- **THEN** each resource that a2p has made in that period is under an agent, and none is without one

### Requirement: Recovery was done by someone else
Each loss of the design's table SHALL have been rehearsed on the environment that stands for production, by a person who followed the documentation and did not write it. The time and what was missing SHALL be in the record, and what the page lacked SHALL be corrected.

#### Scenario: Cluster lost
- **WHEN** the cluster with Crossplane is removed and built again
- **THEN** no cloud resource was deleted or made twice, and every Capacity is `ready` within the time that is then written down

### Requirement: Needs come from teams
A reference scenario SHALL count as validated only when a team that has the need used it for its own workload. What the team needed and did not get SHALL be written down as a change or as a refusal with its reason.

#### Scenario: Nobody has the need
- **WHEN** no team is found for a scenario
- **THEN** it stays a demonstration in the documentation, and no kind is built for it
