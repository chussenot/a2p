# run-plane Specification

## Purpose

What the control plane may expect of an engine that makes Capacities, and an engine's module of the control plane, so that an engine or a cloud can be added or replaced without a change to the API, the records or the other engines.

## Requirements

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
Modules SHALL be compiled in and named in one file of the command. a2p SHALL check, before the server listens and before a command that needs modules acts: names of modules are unique, each speaks the current version of the contract, each kind of the code has a module, a module names only kinds that exist, and no directory of a kind is that of another or inside it. Otherwise it SHALL exit with 1, change nothing and state every fault on a line of its own.

#### Scenario: Kind without a module
- **WHEN** the module `crossplane` is left out
- **THEN** the program exits with 1 and says that `gitlab-group` has no module, before it opened its port

#### Scenario: Two faults
- **WHEN** a module is written for another version of the contract, and an offering names a module that does not exist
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

### Requirement: A kind can have several modules
Which module makes a new Capacity SHALL depend on its offering only. The registry SHALL check that a module executes the kind of each of its offerings, serves for this kind the provider of each of their placements and accepts their settings, and that no two pairs of module and placement write to one directory.

#### Scenario: Module and provider do not fit
- **WHEN** an offering binds the kind `redis` and the module `argocd` to a placement of the provider `aws`
- **THEN** the program exits with 1 and names the offering, the module and the placement

#### Scenario: Kind that nothing offers
- **WHEN** a kind has no offering, neither from the code nor declared
- **THEN** no agent sees it, whatever its policy says, and the server starts

#### Scenario: Service that could not be used
- **WHEN** `redis` is offered in `local-b` and no offering of `attachment` has that placement
- **THEN** the program exits with 1 and names `local-b` and `attachment`

### Requirement: Work is handed out by placement too
A server SHALL deliver, observe, change and release only Capacities whose placement its configuration has, and answer for the others as it does for a module that it does not have.

#### Scenario: Configuration that is not everywhere yet
- **WHEN** a request for a new placement was accepted by a server that has it, and another server was not restarted yet
- **THEN** the other one leaves the Capacity alone, and it becomes `ready`

### Requirement: Evidence has a time
A module SHALL say when its evidence was true, if it did not read it live. It SHALL take the newest evidence whose revision contains the accepted one, and SHALL NOT combine two documents. What it reads live beside a document SHALL count as of the time of the observation.

#### Scenario: Refresh after an apply
- **WHEN** a refresh ended after the apply that made a Capacity
- **THEN** the evidence is that of the refresh, with its time

#### Scenario: Evidence from before the change
- **WHEN** a change was merged and the newest evidence read a revision without it
- **THEN** that evidence is not used for the phase, which is `provisioning`

### Requirement: A new version reaches Capacities step by step
What an engine runs for a Capacity, a chart or an image, SHALL be a version that its file states, not the newest of a branch, for every format after the first. A new version SHALL reach the Capacities of one placement by a reviewed change, for a first few and then for all, and SHALL be able to go back in the same way. A change that an agent requests SHALL keep the version.

#### Scenario: Chart changed in the repository
- **WHEN** a chart is changed on `main` and no rollout was made
- **THEN** no Capacity of format 2 changes

#### Scenario: Version that the platform did not list
- **WHEN** a file names a revision of a chart that the platform has not listed
- **THEN** the cluster refuses it, and the Capacity goes on with the version it has

#### Scenario: First one, then back
- **WHEN** a rollout to one Capacity is merged and then taken back
- **THEN** only this one was changed, and its history names both commits as changes without a request

#### Scenario: Change during a rollout
- **WHEN** a rollout reached a Capacity and not the others, and its owner requests a change
- **THEN** it keeps the new version, and the others keep the former one when they are changed
