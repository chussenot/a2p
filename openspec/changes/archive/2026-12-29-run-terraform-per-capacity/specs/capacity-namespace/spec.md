# capacity-namespace

## ADDED Requirements

### Requirement: A namespace with a state of its own
When an offering of the configuration binds the kind `namespace` to the module `terraform` and a placement, the desired state of a new namespace SHALL be `capacity/terraform/<placement>/namespace/<name>.json`, executed as `terraform-execution` says, with the same three resources, names, labels and annotations, and the `uid` as one more annotation of the namespace. Namespaces of `terraform/platform/capacity` SHALL stay there until they are released, and be changed there.

#### Scenario: Both formats side by side
- **WHEN** a namespace from before and a new one of the same agent are inspected, changed, attached to and released
- **THEN** the answers have the same members and differ in no way that tells the format

#### Scenario: Malformed file of another agent
- **WHEN** a file of format 2 on `main` is malformed
- **THEN** namespaces of both formats are still applied, and only that one is `failed` or without parameters

#### Scenario: Name in both places
- **WHEN** a living namespace has format 1 and anyone requests the same name
- **THEN** the outcome is that of a name that is taken

### Requirement: Live evidence outranks the document
The resources of a namespace SHALL be read from Kubernetes in each observation, whatever its format. The document SHALL decide about the execution only. When it says that a resource matches and the live one does not, the phase SHALL follow the live one.

#### Scenario: Quota edited after a refresh
- **WHEN** the quota of a namespace of format 2 is edited by hand after a refresh said `matching`
- **THEN** the phase is `drifted` at the next observation, without waiting for a refresh

## MODIFIED Requirements

### Requirement: File of a namespace
In the first format the desired state SHALL be `terraform/platform/capacity/<name>.json`, one JSON object with `owner` and the three parameters. For it, Terraform SHALL provide one namespace per file, beside those written in its variables, and refuse a file with another shape.

#### Scenario: File added
- **WHEN** a file is added to the directory and planned
- **THEN** the plan adds three resources and changes none

#### Scenario: Malformed file
- **WHEN** a file lacks a parameter or has another field
- **THEN** the plan fails and names the file

### Requirement: Execution of a namespace
In the first format the condition `Applied` SHALL come from the jobs that apply `terraform/platform` in the pipelines of `main` whose commit contains the last commit of `main` that touched the Capacity's file. It SHALL be `True` when one succeeded, else follow one that runs, else one that waits, else the newest that ended. Without such a job the reason SHALL be `awaiting_execution`, and after 20 without success `Applied` is `Unknown`.

#### Scenario: Pipeline waiting for the runner
- **WHEN** the job is created, pending or waiting for another apply
- **THEN** the phase is `provisioning` with the reason `awaiting_execution`

#### Scenario: Pipeline running
- **WHEN** the job runs and the resources do not match
- **THEN** the phase is `provisioning` with the reason `executing`

#### Scenario: Newer pipeline canceled while an older one runs
- **WHEN** a job that applies the accepted commit runs, and the job of a newer pipeline waits or was canceled
- **THEN** the reason is `executing`

#### Scenario: Later pipeline of another Capacity
- **WHEN** the Capacity was applied, and a later pipeline for another one is pending or failed
- **THEN** `Applied` stays `True`

#### Scenario: History hidden by a merge
- **WHEN** a Capacity was created and released in GitLab before both commits came back through one merge commit of GitHub
- **THEN** its phase is `released`, as before the round trip

#### Scenario: Pipeline canceled
- **WHEN** the owner cancels the job before the resources exist
- **THEN** the phase is `failed` with the reason `execution_canceled`

#### Scenario: Apply that stops half way
- **WHEN** the apply creates the namespace and fails on the quota
- **THEN** the phase is `failed` with the reason `partially_applied`, with the namespace `matching` and the quota `absent`
