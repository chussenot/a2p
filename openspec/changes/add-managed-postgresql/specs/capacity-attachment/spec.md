# capacity-attachment

## ADDED Requirements

### Requirement: Attachment to a service outside the cluster
For a service that a cloud provides, the job that delivers the credential SHALL run in a namespace for jobs of the service's placement, with an identity that can only describe a2p's services in that placement and read their administrators' secrets. No identity that can change the cloud SHALL be available in that namespace. The user, the rotation, the Secret and the end SHALL be as for a service in the cluster. The connection from the job and the `url` in the Secret SHALL verify the certificate.

#### Scenario: Whole life
- **WHEN** an attachment to a managed `postgresql` is requested, rotated and released
- **THEN** each step ends as for one in the cluster, and the former password and the dropped user are refused by the database

#### Scenario: Right after the service
- **WHEN** a service is on `main` and is still being made, and its owner requests an attachment
- **THEN** the request is accepted, the attachment is `reconciling` while its job waits, and it is `ready` within 5 minutes after the service is

#### Scenario: Another database of the account
- **WHEN** the identity of the job reads the administrator's secret of a database that a2p did not make
- **THEN** the cloud refuses

#### Scenario: Identity of the job
- **WHEN** the identity of the job tries to change the instance, to read another secret or to take another role
- **THEN** the cloud refuses

### Requirement: A job outside the cluster checks the owner
Before it reads a secret, the job for a service that a cloud provides SHALL compare the `uid` and the owner that the cloud has for the service with those of the attachment, and the owner of the agent's namespace too. When one differs, it SHALL fail and change nothing. The job that ends an attachment SHALL compare the service only. This SHALL NOT depend on a2p.

#### Scenario: Database of another agent
- **WHEN** a file that attaches the database of one agent to the namespace of another is merged by hand
- **THEN** no user is made, no Secret is written, and the attachment is not `ready`

#### Scenario: Namespace that went first
- **WHEN** an attachment is released after its namespace was removed by hand
- **THEN** its user is dropped from the database, and it is `released`

#### Scenario: Name that another agent has now
- **WHEN** a rejected attachment is opened again and merged after its database was released and another agent has that name
- **THEN** nothing is delivered

## MODIFIED Requirements

### Requirement: The credential is made in the cluster
After each complete synchronization of an attachment, a job SHALL deliver, for a service in the cluster in the namespace of that service, unless `The job delivers only when it must` says otherwise: it SHALL make a password, 32 random bytes as 64 hexadecimal digits, create or alter the user `att_<name>` of the attachment inside the service's pod, verify a login through the address of the Service, and then write the Secret `a2p-att-<alias>` in the namespace `a2p-ns-<namespace>`.

#### Scenario: Delivered
- **WHEN** an attachment to a `redis` is `ready`
- **THEN** the Secret has the keys `host`, `port`, `username`, `password`, `url` and `rotation`, the `url` is `redis://<username>:<password>@<host>:6379`, and a pod of the agent's namespace that takes them as its environment can write and read a key

#### Scenario: What the user may do
- **WHEN** the delivered user is used
- **THEN** it reads and writes the data of that service, cannot administer it, and is refused by another service of the same kind

#### Scenario: Job that fails after it altered the user
- **WHEN** the job stops between the alteration of the user and the writing of the Secret
- **THEN** its next run makes another password and delivers that one

### Requirement: Rights of the jobs
For a service in the cluster, the ServiceAccount of the job SHALL be allowed, in the namespace of the service, to `get` the service's pod and to `create` its `pods/exec`, by the name of that pod, and, in the agent's namespace, to `get` and `patch` the Secret of the attachment, by its name. The ServiceAccount of the job that ends an attachment SHALL have the first two rights only. Neither SHALL have another right.

#### Scenario: Outside its task
- **WHEN** the token of the job is used to read another Secret, to list Secrets, or to run a command in another pod of the service's namespace
- **THEN** the Kubernetes API answers 403

### Requirement: Objects of an attachment stay with its owner
The cluster SHALL refuse to create or change a Secret, a ServiceAccount, a Role, a RoleBinding or a Job that has the annotation of an attachment in a namespace whose owner annotation is not that of the object or is missing, and when the rule cannot be evaluated. Only the namespaces for jobs of a placement, which no agent can have, are left out. The refusal SHALL be a fixed text that names no agent. So an attachment whose service or namespace came to another agent delivers nothing.

#### Scenario: Namespace that came to another agent
- **WHEN** the namespace of an attachment was taken off `main` by hand and another agent has that name now
- **THEN** Kubernetes refuses the Secret and the Role, the phase is `degraded` with the refusal, a rotation does not help, and the other agent's namespace has nothing of the attachment

#### Scenario: Service that came to another agent
- **WHEN** a rejected attachment is reopened and merged after its service was released and another agent has that name
- **THEN** Kubernetes refuses its ServiceAccount, Role and Job in the service's namespace, and no user is made

### Requirement: File of an attachment
The desired state SHALL be `platform/a2p-attachments/<name>.json`, or if declared `capacity/argocd/<placement>/attachment/<name>.json`: an Argo CD Application `a2p-att-<name>` of the chart `platform/attachment`, or `attachment-managed` for a service outside the cluster. Its values SHALL be name, owner, service, both namespaces, alias and rotation, if declared both ids too. It SHALL have the owner as an annotation, three finalizers, at most 5 retries of a synchronization, and no credential.

#### Scenario: Finalizers in the file
- **WHEN** `a2p-attachments` has synchronized an attachment, and the attachment is released
- **THEN** the job that ends it runs: without the finalizers in the file, the parent removes those that Argo CD adds, and the user would stay

#### Scenario: Execution
- **WHEN** the file of an attachment is merged
- **THEN** the Application of its directory, `a2p-attachments` or that of the placement, delivers it, and the rules of execution of a cache apply with that Application

#### Scenario: Beside the platform's Applications
- **WHEN** an attachment is requested, rotated and released
- **THEN** no Application but the one that delivers it and its own changes, and the Application of the service does not change
