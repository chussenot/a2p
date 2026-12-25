# capacity-cache Specification

## Purpose

The kind `cache`: an in-memory Redis for one agent, installed by Argo CD as an Application of its own.

## Requirements

### Requirement: Parameters of a cache
The kind `cache` SHALL have one required whole-number parameter, `memory_mib`, from 16 to 256: the most the cache keeps before it evicts the least recently used keys.

#### Scenario: Out of range
- **WHEN** `memory_mib` is 8 or 512
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.memory_mib`

### Requirement: File of a cache
The desired state SHALL be `platform/a2p-caches/<name>.json`, one Argo CD Application named `a2p-cache-<name>` that installs the chart of the repository in the namespace of the same name, with the memory, the name and the owner as its values and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Beside the platform's Applications
- **WHEN** a cache is requested, changed and released
- **THEN** no Application but `a2p-caches` and the cache's own changes

### Requirement: Resources of a cache
The chart SHALL install the namespace, one Redis without persistence and with a memory limit, and a Service `cache` on port 6379 that is reachable inside the cluster only. It SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Usable cache
- **WHEN** a cache with 32 MiB is `ready`
- **THEN** a pod of the cluster can write and read a key at `cache.a2p-cache-<name>.svc:6379`, and `CONFIG GET maxmemory` answers 33554432

### Requirement: Stated absence of access control
A cache SHALL have no password and no network restriction, and the description of the kind in `GET /kinds` and in the documentation SHALL say that every pod of the cluster can read and write it.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `cache` lists the kinds
- **THEN** the description says that a cache is not for secrets, and why

### Requirement: Evidence for a ready cache
A cache SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`.

#### Scenario: Application created, nothing installed yet
- **WHEN** the cache's Application is as desired and its namespace does not exist yet
- **THEN** the phase is `reconciling`

#### Scenario: Status of the previous values
- **WHEN** the Application was changed and Argo CD's status still refers to the source before
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Pod that does not start
- **WHEN** the first pod of a cache does not start within a minute and Argo CD reports the Application `Degraded`
- **THEN** the phase is `degraded` with the reason `provider_error`

#### Scenario: Pod that fails later
- **WHEN** the pod of a cache that was `ready` stops working and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling`

#### Scenario: Resource changed by hand
- **WHEN** someone changes the Redis Deployment, also only its number of pods
- **THEN** the phase leaves `ready` until Argo CD has put it back

### Requirement: Execution of a cache
Two synchronisations SHALL be told apart: that of the Application `a2p-caches`, which creates, changes or removes the cache's Application, is the execution; that of the cache's own Application is the reconciliation. The delivery rules SHALL apply to the first.

#### Scenario: Not delivered
- **WHEN** the merge request is merged and Argo CD has not compared that revision yet
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Object that Kubernetes refuses
- **WHEN** Kubernetes refuses an object of the cache and Argo CD is still trying again
- **THEN** the phase is `degraded` with the message of the refusal

#### Scenario: Chart that cannot be rendered
- **WHEN** the cache's Application exists as desired and Argo CD reports an error in rendering or applying it
- **THEN** the phase is `degraded` with Argo CD's message

### Requirement: End of a release of a cache
A cache SHALL be `released` when both its Application and its namespace are gone. What the cache held is lost, and the merge request of the release SHALL say so.

#### Scenario: Namespace still terminating
- **WHEN** the Application is gone and the namespace is terminating
- **THEN** the phase is `releasing`

### Requirement: A release of a cache is not undone
While the Application of a cache is being deleted, the cluster SHALL refuse to create the namespace of that cache, whoever asks. Other caches and other namespaces SHALL NOT be affected. While the API server cannot read the Applications, it SHALL refuse nothing.

#### Scenario: Argo CD repairs what it is deleting
- **WHEN** a synchronization of a cache's Application runs, and is retried, while that Application is being deleted
- **THEN** the namespace is not made again, the Application goes, and the phase becomes `released`

#### Scenario: Another cache meanwhile
- **WHEN** another cache is requested while one is being deleted
- **THEN** its namespace is created
