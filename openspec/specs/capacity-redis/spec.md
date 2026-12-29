# capacity-redis Specification

## Purpose

What a `redis` is: a Redis of one agent with a plan, which keeps its data on a volume and which nobody uses without an attachment. This specification covers its parameters and plans, its file, what is installed, what proves that it is ready, what a release destroys and the limits that its description states.

## Requirements

### Requirement: Parameters of a redis
The kind `redis` SHALL belong to the version `2026-12-25` of the capability, be attachable, and have one required, immutable parameter, `plan`, with the values `small` and `medium`, and those that the configuration adds (`capacity-offerings`). `small` SHALL be 64 MiB of memory and 512 MiB of storage, `medium` 256 MiB and 2048 MiB. Its description SHALL state these numbers, and that neither has backups or a second pod.

#### Scenario: Unknown plan
- **WHEN** an agent requests a `redis` with the plan `large`
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.plan`

#### Scenario: Change of plan
- **WHEN** the owner of a `redis` of the plan `small`, whose policy allows both plans, sends a change with the plan `medium`
- **THEN** the outcome is `invalid_parameters`, its message says that the plan cannot be changed, and nothing is written

### Requirement: File of a redis
For the plans of the code, the desired state SHALL be `platform/a2p-redis/<name>.json`, one Argo CD Application named `a2p-redis-<name>` that installs the chart `platform/redis` of the repository, with the name, the owner, the plan and the two numbers of the plan as its values, and the owner as an annotation. It SHALL have the finalizer that removes what it installed.

#### Scenario: Reviewer reads the merge request
- **WHEN** a `redis` of the plan `small` is requested
- **THEN** the file of the merge request has `"memoryMiB": 64` and `"storageMiB": 512`

#### Scenario: Beside the platform's Applications
- **WHEN** a `redis` is requested and released
- **THEN** no Application but `a2p-redis` and its own changes

### Requirement: Resources of a redis
The chart SHALL install the namespace `a2p-redis-<name>` with the owner's annotation, one Redis with a volume claim of the plan's storage, and a Service `redis` on port 6379. Redis SHALL keep its data and its users on the volume, SHALL refuse writes when the plan's memory is full, and SHALL run as a user without privileges, with an image the node already has.

#### Scenario: Memory of the plan
- **WHEN** a `redis` of the plan `small` is `ready`
- **THEN** `CONFIG GET maxmemory` answers 67108864, `maxmemory-policy` is `noeviction`, and the memory limit of the pod is 134217728, as a cache of 64 MiB has

#### Scenario: Pod started again
- **WHEN** the pod of a `redis` is deleted and its successor is working
- **THEN** the keys are there, and a credential that an attachment delivered before still works

### Requirement: A redis needs a credential
A `redis` SHALL refuse every command of a connection that did not authenticate as a user. Its only users SHALL be those of its attachments and one administrator, `a2p_admin`, a name that no attachment can have, whose password is made at each start of the pod and kept in the pod's memory: the users' file on the volume has its digest only, and no Secret, file of the repository or log has it.

#### Scenario: No password
- **WHEN** a pod of the cluster sends `PING` to a `redis` without authenticating
- **THEN** the answer is `NOAUTH`

#### Scenario: Users' file
- **WHEN** the users' file on the volume of a `redis` is read
- **THEN** every password in it is a digest

#### Scenario: User of an attachment
- **WHEN** the user of an attachment, which has every command but those of the category `@admin`, sends `ACL LIST`, `CONFIG SET`, `SHUTDOWN` or `MONITOR`
- **THEN** the answer is `NOPERM`, `DEBUG` is refused as Redis refuses it to everyone, and `KEYS` and `FLUSHALL` are served: the data is the agent's

### Requirement: Stated limits of a redis
The description of the kind and the documentation SHALL say that every pod of the cluster can reach the port, that a2p does not encrypt the connection, that the password is the only protection, that the service is one pod with one volume and no backup, and that a pod which does not start shows `reconciling` until it starts or the service is released. The documentation SHALL also say that this cluster's storage class does not enforce the size of a volume.

#### Scenario: Agent reads the kinds
- **WHEN** an agent allowed to request a `redis` lists the kinds
- **THEN** the description says these five things

### Requirement: Evidence for a ready redis
A `redis` SHALL be `ready` only when its Application has the desired source, values and owner, Argo CD compared that very source and reports it `Synced`, and its health is `Healthy`: the observation is that of a cache. The rules of execution of a cache SHALL apply, with `a2p-redis` as the Application that delivers.

#### Scenario: Volume not bound yet
- **WHEN** the Application is as desired and its pod waits for its volume
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Not delivered
- **WHEN** the merge request is merged and Argo CD has not compared that revision of `a2p-redis` yet
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Pod that does not start
- **WHEN** the pod of a `redis` does not start, or stops, and Argo CD reports the Application `Progressing`
- **THEN** the phase is `reconciling` with the message of a cache that is being installed, for as long as it lasts, unlike a cache; a start or a release ends it

### Requirement: End of a release of a redis
A `redis` SHALL be `released` when both its Application and its namespace are gone. Its keys, its volume and its users are destroyed, nothing of them can be restored, and the merge request of the release SHALL say so. While its Application is being deleted, the cluster SHALL refuse to create its namespace, as for a cache.

#### Scenario: Namespace still terminating
- **WHEN** the Application is gone and the namespace is terminating
- **THEN** the phase is `releasing`

#### Scenario: Released
- **WHEN** a `redis` is `released`
- **THEN** its Application and its namespace are gone, the claim of its volume with the namespace, and within a minute the cluster has no volume that was its own
