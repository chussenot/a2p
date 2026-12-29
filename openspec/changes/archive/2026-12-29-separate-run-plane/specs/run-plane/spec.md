# run-plane

## ADDED Requirements

### Requirement: The control plane reaches an engine through a module only
Every kind SHALL be executed by a module that implements one contract. The package that serves agents and the one that keeps records SHALL NOT import a module, and SHALL NOT decide by the name of a kind how a Capacity is rendered, executed or observed. The package of the domain SHALL import no other package of a2p.

#### Scenario: Direction of the imports
- **WHEN** the imports of the packages are listed
- **THEN** `capacity` and `ucp` import no package of a2p, `runplane` imports `capacity` and `upstream` only, `server` and `store` import no module, no module imports `server`, `store` or `ucp`, and the tests fail otherwise

#### Scenario: Kind without a line in the server
- **WHEN** a test adds a kind and a module for it
- **THEN** it is listed, requested, delivered, observed and released, without a change in `server` or `store`

### Requirement: A module writes to nothing
A module SHALL turn a Capacity into the content of one file, and SHALL read what became of it. It SHALL NOT write to GitLab, Kubernetes, a database or a cloud, start a process, or open a connection other than through the read-only interfaces it was given. The control plane SHALL deliver every file, by the two writes of `capacity-requests`.

#### Scenario: A third write
- **WHEN** a module calls a method of a client that writes, or states the import of a package that opens connections or starts processes
- **THEN** the tests fail

### Requirement: The same Capacity gives the same file
For the same Capacity, as the control plane hands it over, a module SHALL render the same bytes, at any time and on any server. It SHALL read back what it rendered as the same Capacity, and SHALL refuse a file that it would not have written for the Capacity it finds in it. The file's path SHALL be derived from the Capacity, and no two Capacities SHALL have the same one.

#### Scenario: Read back
- **WHEN** a rendered file is parsed
- **THEN** the result has the same owner and parameters, and rendering it again gives the same bytes

#### Scenario: File with something added
- **WHEN** a field is added to a rendered file by hand
- **THEN** the module refuses it, and the Capacity shows no parameters rather than wrong ones

### Requirement: A module returns evidence and no phase
An observation by a module SHALL consist of what the engine did for the accepted revision, with the run that did it when there is one, and the state and health of each resource. The phase, its reason and the conditions SHALL be decided by the domain, from the evidence, by the same rules for every module. A module SHALL make its evidence from structured data only, never from a log, and SHALL NOT return a credential.

#### Scenario: Same evidence from two engines
- **WHEN** two modules return the same execution and the same states and healths
- **THEN** the phases and reasons are the same

### Requirement: An engine that is silent is unknown
When the engine or the cluster does not answer, a module SHALL return evidence that says so, and the phase SHALL follow `capacity-lifecycle`: never a guess, and never the end of a Capacity. When GitLab does not answer, the observation SHALL fail and the former one SHALL stay. After one call that got no answer, a module SHALL NOT ask the same system again in that observation.

#### Scenario: Cluster silent
- **WHEN** Kubernetes accepts connections and does not answer, for each module
- **THEN** one call was made, the condition `Available` is `Unknown`, and the Capacity has not ended

#### Scenario: GitLab silent
- **WHEN** GitLab does not answer while a module observes
- **THEN** the observation has failed and nothing is recorded

### Requirement: The registry is checked before the server listens
Modules SHALL be compiled in and named in one file of the command. a2p SHALL check, before the server listens and before a command that needs modules acts: names of modules are unique, each speaks the current version of the contract, each kind has exactly one module, a module names only kinds that exist, and no directory of a kind is that of another or inside it. Otherwise it SHALL exit with 1, change nothing and state every fault on a line of its own.

#### Scenario: Kind without a module
- **WHEN** the module `crossplane` is left out
- **THEN** the program exits with 1 and says that `gitlab-group` has no module, before it opened its port

#### Scenario: Two faults
- **WHEN** a module is written for another version of the contract and two modules name `redis`
- **THEN** both faults are stated

#### Scenario: Nothing registers itself
- **WHEN** a package of a module is imported and not named to the registry
- **THEN** the registry does not have it

### Requirement: Existing Capacities do not notice modules
With a configuration that the version before modules understands, and for its nine kinds, the path and the bytes of a file, the record in the commit, the answers in `2026-12-24` and `2026-12-25`, the catalog, the messages, the phases and the events that an agent can read SHALL be those of that version.

#### Scenario: Files
- **WHEN** a Capacity of each of `namespace`, `gitlab-group`, `cache`, `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka` and `attachment` is rendered
- **THEN** its file is equal, byte for byte, to the one the version before modules wrote

#### Scenario: Upgrade in place
- **WHEN** a server with modules starts on the database and the cluster of the version before, with a living Capacity of each kind
- **THEN** no event is recorded because of the upgrade, each Capacity keeps its phase, and each can be changed and released

#### Scenario: Way back
- **WHEN** the version before modules is started again afterwards
- **THEN** it works on the same database

### Requirement: Every module passes one conformance test
There SHALL be one test, written against the contract, that every module of the repository passes: description, reproducible files, refusal of foreign files, silent engine, absent resources after a release, and no output that looks like a credential. A module that does not run it SHALL fail the build.

#### Scenario: New module
- **WHEN** a package of a module is added and does not call the conformance test
- **THEN** the tests fail and name it
