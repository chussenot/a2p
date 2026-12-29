# capacity-attachment

## MODIFIED Requirements

### Requirement: File of an attachment
The desired state SHALL be `platform/a2p-attachments/<name>.json`, or with a declared offering `capacity/argocd/<placement>/attachment/<name>.json`: one Argo CD Application `a2p-att-<name>` of the chart `platform/attachment`, with name, owner, service, both namespaces, alias and rotation as values, in the second case also both ids, the owner as an annotation, its three finalizers, and the synchronization policy of a cache with at most 5 retries. It SHALL contain no credential.

#### Scenario: Finalizers in the file
- **WHEN** `a2p-attachments` has synchronized an attachment, and the attachment is released
- **THEN** the job that ends it runs: without the finalizers in the file, the parent removes those that Argo CD adds, and the user would stay

#### Scenario: Execution
- **WHEN** the file of an attachment is merged
- **THEN** the Application of its directory, `a2p-attachments` or that of the placement, delivers it, and the rules of execution of a cache apply with that Application

#### Scenario: Beside the platform's Applications
- **WHEN** an attachment is requested, rotated and released
- **THEN** no Application but the one that delivers it and its own changes, and the Application of the service does not change
