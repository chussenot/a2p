# capacity-access

## ADDED Requirements

### Requirement: Parameters of an access
The kind `access` SHALL belong to `2027-01-01` and have four required parameters: `service`, the id of a Capacity whose kind connects by `access`; `namespace`, the name of a Capacity of the kind `namespace`; `service_account`, a DNS label; and `role`, `read-only` or `read-write`. All but `role` SHALL be immutable. The references SHALL follow the rules of an attachment: Capacities of the calling agent, on `main`, without a release.

#### Scenario: Storage of another agent
- **WHEN** an agent names the `object-storage` of another agent
- **THEN** the outcome is `invalid_parameters` at `$.parameters.service`, with the message for one that does not exist, and nothing is written

#### Scenario: Kind that is attached
- **WHEN** `service` is a `redis`
- **THEN** the outcome is `invalid_parameters` at `$.parameters.service`

#### Scenario: Same workload twice
- **WHEN** a living access has the same service, namespace and ServiceAccount
- **THEN** the outcome is `invalid_parameters` and its message names that access

### Requirement: A workload uses its own identity
An access SHALL let pods that run as this ServiceAccount in this namespace use this one service, with short-lived credentials that the cloud gives for the token of the ServiceAccount. There SHALL be no key, no password and no Secret, and a2p SHALL write nothing in the namespace. The connection SHALL give what a pod must be told.

#### Scenario: Pod of the workload
- **WHEN** a pod runs as the ServiceAccount, with what the connection says
- **THEN** it can read, and with `read-write` also write and delete, objects of this storage

#### Scenario: Any other pod
- **WHEN** a pod of another ServiceAccount, of another namespace, or of another agent asks for the same role or uses the same names
- **THEN** the cloud refuses it

### Requirement: An access is no more than its role
With an access, a workload SHALL NOT be able to change the configuration of the service, to delete former versions, to give access to anyone, or to reach another resource.

#### Scenario: Attempts of a writer
- **WHEN** a workload with `read-write` tries to change the bucket's policy, to delete a version, to list another bucket or to make a role
- **THEN** each is refused by the cloud

#### Scenario: Role lowered
- **WHEN** a change from `read-write` to `read-only` is merged and applied
- **THEN** writes are refused after the time that the documentation states

### Requirement: The end of an access
A release SHALL remove the permission first and the identity afterwards. `released` SHALL mean that both are gone in the cloud. The documentation SHALL state how long a session that existed could still be used, as measured, and that the provider promises no time.

#### Scenario: Running pod
- **WHEN** the access of a running pod is released
- **THEN** its requests are refused after some time without a restart of the pod, and a new session cannot be had

#### Scenario: Namespace in use
- **WHEN** the owner releases the namespace or the service that an access names
- **THEN** the outcome is `in_use`

#### Scenario: Namespace in use, seen from a former version
- **WHEN** the owner releases, in `2026-12-25`, a namespace that an access and an attachment name
- **THEN** the outcome is `in_use`, and its message names the attachment and says that one other Capacity uses the namespace, without its kind or name

### Requirement: An access is made where its service is
The module and the placement of an access SHALL be those of its service. An agent whose policy names the kind `access` SHALL NOT need the placement in addition.

#### Scenario: Policy lost the placement
- **WHEN** the agent owns a storage in a placement that its policy no longer lists
- **THEN** an access to it is accepted

### Requirement: The engine checks the owner of a grant
Whoever wrote the file of an access, the engine SHALL refuse it unless the files of its service and of its namespace are on `main` with the same owner. This SHALL NOT depend on a2p.

#### Scenario: Merge request without a2p
- **WHEN** a file that grants the storage of one agent to the workload of another is merged by hand
- **THEN** its execution fails with a message that says so, and the workload is refused by the cloud

#### Scenario: Rejected request, opened again
- **WHEN** the request for an access was rejected, the service was released and requested by another agent, and the first merge request is opened again and merged
- **THEN** nothing is granted

### Requirement: A grant does not follow a namespace to another agent
The creation of a namespace SHALL be refused with `name_unavailable` while a living access of another agent names it. An access whose namespace is gone or has another owner SHALL be `drifted`, with a message that says so.

#### Scenario: Name of the namespace asked for
- **WHEN** a namespace that an access names was taken off `main` by hand, and another agent requests that name
- **THEN** the outcome is `name_unavailable`

#### Scenario: Namespace that came to another agent without a2p
- **WHEN** a file that gives this namespace to another agent is merged by hand
- **THEN** the access is `drifted` at the next observation, and the documentation tells the platform to remove it

#### Scenario: Grant that ends before its namespace
- **WHEN** an access is released and its namespace lives on
- **THEN** the access is `released`
