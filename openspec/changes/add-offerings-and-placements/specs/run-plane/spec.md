# run-plane

## ADDED Requirements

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

## MODIFIED Requirements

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
