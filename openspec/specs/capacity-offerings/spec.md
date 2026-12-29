# capacity-offerings Specification

## Purpose

What an operator offers, where it is made and with which settings, so that an agent asks for a plan and never for an engine, an account or a cluster.

## Requirements

### Requirement: Placements are declared
The configuration SHALL be able to declare placements, each with a name, a provider among `kubernetes`, `aws` and `gcp`, an environment, for a cloud an account, a region and a residency, and what each engine needs to know of the place. `local`, the cluster of the server, SHALL always exist. A placement SHALL hold no credential. A declaration that is not complete, or that has an unknown member, SHALL prevent the start.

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

### Requirement: Offerings are declared
The configuration SHALL be able to declare offerings: a kind, its plan if it has plans, a module, settings that this module knows, placements that it serves, and a description. For a kind without plans it SHALL replace that of the code, for new Capacities only. Two with the same kind and plan, a plan of the code, or an unknown name SHALL prevent the start; a kind that goes where its service is can have one per placement and module.

#### Scenario: Setting that the module does not know
- **WHEN** an offering has the setting `memory_mb`
- **THEN** the server exits with 1 and names the offering and the setting

#### Scenario: Plan of the code
- **WHEN** an offering declares the plan `small` for `redis`
- **THEN** the server exits with 1 and says that this plan is in the code

#### Scenario: Plan from the configuration
- **WHEN** an agent whose policy names the declared plan `tiny` lists the kinds
- **THEN** `tiny` is among the values of `plan`, and its description is in that of the parameter

### Requirement: The control plane chooses the placement
A Capacity SHALL be made in the first placement of its offering that the policy of the agent lists, chosen in the transaction that accepts the request. There SHALL be no other criterion. When there is none, the outcome SHALL be `limit_exceeded` on `plan`, or for a kind without plans the outcome of a kind that the policy does not name. The placement SHALL be recorded with the Capacity and SHALL NOT change.

#### Scenario: Second choice
- **WHEN** an offering has the placements `local-b` and `local` and the policy lists `local` only
- **THEN** the Capacity is made in `local`

#### Scenario: Placement that is down
- **WHEN** the first allowed placement does not work at the moment
- **THEN** the Capacity is still made there, and waits

#### Scenario: Policy changed afterwards
- **WHEN** an agent loses a placement in its policy and changes or releases a Capacity that is there
- **THEN** the request is accepted, and the Capacity stays there

### Requirement: An agent does not see where
No request SHALL have a member for a placement, an account, a cluster, a role, a module or an engine, and one that is sent SHALL be refused as an unknown field. No refusal SHALL name a placement. An administrator SHALL see it: `a2p capacity show` gives it.

#### Scenario: Agent that tries
- **WHEN** a request has the parameter `placement` or `region`
- **THEN** the outcome is `invalid_parameters` and nothing is written

### Requirement: A file states what its offering meant
The settings of the offering SHALL be written into the file of a Capacity and read back from it. A changed offering SHALL change no Capacity: neither its phase nor its file. A change that an agent requests SHALL keep the settings of the file. What a request will write SHALL be recorded when it is accepted, and delivered as recorded.

#### Scenario: Offering changed before the delivery
- **WHEN** a request was accepted, and its offering is changed or removed, or its placement gets another revision, before a server delivers it
- **THEN** the merge request has the settings and the revision of the acceptance

#### Scenario: Offering changed
- **WHEN** the memory of an offering is raised and the server is started again
- **THEN** its Capacities are `ready` with the former memory, and a new one has the new memory

#### Scenario: Changed by its agent afterwards
- **WHEN** a setting of the offering of a kind without plans was changed, and the owner of a Capacity from before changes a parameter
- **THEN** the merge request changes that parameter only

### Requirement: An offering ends in an orderly way
An offering that is taken out of the configuration SHALL be refused for new Capacities, and those that exist SHALL be observed, changed and released as before. A module or a placement that a living Capacity has SHALL NOT be missing from the configuration: the server SHALL NOT start, and SHALL state how many Capacities need it.

#### Scenario: Offering removed
- **WHEN** the offering of `tiny` is taken out and one Capacity of it is living
- **THEN** a new request for `tiny` is refused as an unknown plan, and the living one is `ready` and can be released

#### Scenario: Placement removed too early
- **WHEN** `local-b` is taken out of the configuration while a Capacity is there
- **THEN** the server exits with 1 and names `local-b`

### Requirement: An attachment is where its service is
An attachment SHALL be made in the placement of its service, by the offering of that placement, whatever placements the policy lists. Its namespace SHALL be able to be in another placement of the same cluster.

#### Scenario: Service in another placement
- **WHEN** an agent attaches a `redis` in `local-b` to its namespace in `local`
- **THEN** the attachment is recorded in `local-b`, its file is under that placement, and the namespace has the Secret

### Requirement: A requested Application is what a2p would have written
The cluster SHALL refuse an Application of a request whose project, repository, path, revision or destination is not one that the platform lists for its placement, whose values have a key that is not listed for the chart, or that changes the chart by other means. An Application SHALL count as the platform's own by who delivered it, never by its name alone. This SHALL NOT depend on a2p, and SHALL hold for every format.

#### Scenario: Name of the platform
- **WHEN** a merged file has an Application with the name of one of the platform's and another source
- **THEN** it is refused, and the platform's Application does not change

#### Scenario: Another image
- **WHEN** a merged file has a value that a2p does not write, such as `image`
- **THEN** the cluster refuses it

#### Scenario: File that follows a branch
- **WHEN** a merged file has an Application with the revision of an unprotected branch, or with a second source
- **THEN** the cluster refuses it, Argo CD reports the refusal, and nothing of it is installed

#### Scenario: Application that is being deleted
- **WHEN** a file was removed, and before its Application has ended a merged file gives it another source, or it had a finalizer that is not one of Argo CD's
- **THEN** the cluster refuses the change, and the finalizer already when the Application is made

#### Scenario: Another project
- **WHEN** a file under the placement `local-b` names the project `default`
- **THEN** the cluster refuses it

### Requirement: Git alone gives back the placement
The path of a file SHALL be enough to know its module, placement, kind and name. An import into an empty database SHALL record them. Its id SHALL be that of the file, if that has one. For one that is not on `main`, the record of its merge request SHALL say all of them. A file in a directory of a module or placement that is not configured SHALL be named and SHALL NOT be imported.

#### Scenario: Database lost
- **WHEN** the database is lost and the import is applied
- **THEN** a Capacity in `local-b` has its placement, module, settings and owner again, and is `ready` at the next observation

#### Scenario: One id twice
- **WHEN** a merge request states the id of a Capacity that is on `main` under another name
- **THEN** the import names both and imports neither

#### Scenario: Plan that is not in the code
- **WHEN** the import finds an open merge request for a `redis` of the declared plan `tiny`
- **THEN** it records the request with its placement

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
