# Spec Delta

## Purpose

The kind `cache`: an in-memory Redis for one agent, installed by Argo CD as an Application of its own.

## ADDED Requirements

### Requirement: Parameters of a cache
The kind `cache` SHALL have one required whole-number parameter, `memory_mib`, from 16 to 256: the most the cache keeps before it evicts the least recently used keys.

#### Scenario: Out of range
- **WHEN** `memory_mib` is 8 or 512
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.memory_mib`

### Requirement: File of a cache
The desired state SHALL be `platform/apps/a2p-cache-<name>.json`, one Argo CD Application named `a2p-cache-<name>` that installs the chart of the repository in the namespace of the same name, with the memory as its value and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a cache is requested, changed and released
- **THEN** no other Application changes, and the Application `platform` stays healthy

### Requirement: Resources of a cache
The chart SHALL install the namespace, one Redis without persistence and with a memory limit, and a Service `cache` on port 6379 that is reachable inside the cluster only. It SHALL run as a user without privileges, with an image the node already has. A policy SHALL admit clients only from namespaces labelled `a2p.chussenot.github.io/cache-client=<name>`.

#### Scenario: Usable cache
- **WHEN** a cache with 32 MiB is `ready`
- **THEN** a pod in a namespace with the label can write and read a key at `cache.a2p-cache-<name>.svc:6379`, and `CONFIG GET maxmemory` answers 33554432

#### Scenario: Other namespace
- **WHEN** a pod of a namespace without the label connects
- **THEN** the connection is refused or times out

### Requirement: Evidence for a ready cache
A cache SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`.

#### Scenario: Status of the previous values
- **WHEN** the Application was changed and Argo CD's status still refers to the source before
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Pod that does not start
- **WHEN** Argo CD reports the Application `Degraded`
- **THEN** the phase is `degraded` with the reason `provider_error`

#### Scenario: Resource changed by hand
- **WHEN** someone changes the Redis Deployment
- **THEN** the phase leaves `ready` until Argo CD has put it back

### Requirement: Execution of a cache
Two synchronisations SHALL be told apart: that of the Application `platform`, which creates, changes or removes the cache's Application, is the execution; that of the cache's own Application is the reconciliation. The delivery rules SHALL apply to the first.

#### Scenario: Not delivered
- **WHEN** the merge request is merged and the checkout was not updated
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Chart that cannot be rendered
- **WHEN** the cache's Application exists as desired and Argo CD reports an error in rendering or applying it
- **THEN** the phase is `degraded` with Argo CD's message

### Requirement: End of a release of a cache
A cache SHALL be `released` when both its Application and its namespace are gone. What the cache held is lost, and the merge request of the release SHALL say so.

#### Scenario: Namespace still terminating
- **WHEN** the Application is gone and the namespace is terminating
- **THEN** the phase is `releasing`
