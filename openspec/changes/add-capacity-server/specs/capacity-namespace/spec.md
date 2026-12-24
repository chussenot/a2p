# Spec Delta

## Purpose

The kind `namespace`: a Kubernetes namespace with a limit on what its pods may use, provisioned by Terraform in the pipeline of the cluster's GitLab.

## ADDED Requirements

### Requirement: Parameters of a namespace
The kind `namespace` SHALL have three required whole-number parameters: `cpu_millicores` from 100 to 4000, `memory_mib` from 128 to 8192 and `pods` from 1 to 50.

#### Scenario: Out of range
- **WHEN** `memory_mib` is 64
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.memory_mib` and the range

### Requirement: File of a namespace
The desired state SHALL be `terraform/platform/capacity/<name>.json`, one JSON object with `owner` and the three parameters. Terraform SHALL provide one namespace per file, beside those written in its variables, and refuse a file with another shape.

#### Scenario: File added
- **WHEN** a file is added to the directory and planned
- **THEN** the plan adds three resources and changes none

#### Scenario: Malformed file
- **WHEN** a file lacks a parameter or has another field
- **THEN** the plan fails and names the file

### Requirement: Resources of a namespace
Terraform SHALL make the namespace `a2p-ns-<name>`, labelled `app.kubernetes.io/managed-by=terraform` and annotated with its owner, a quota `capacity` with the CPU and memory its pods may request, the memory they may be limited to and their number, and a limit range `defaults` for containers that state nothing.

#### Scenario: Provisioned namespace
- **WHEN** a namespace with 500 millicores, 512 MiB and 5 pods is applied
- **THEN** its quota has `requests.cpu` 500m, `requests.memory` and `limits.memory` 512Mi, and `pods` 5

### Requirement: Execution of a namespace
The condition `Applied` SHALL come from the jobs that apply `terraform/platform` in the pipelines of `main` whose commit contains the last commit of `main` that touched the Capacity's file. It SHALL be `True` when one of them succeeded. Otherwise it SHALL follow a job that runs, else one that waits, else the newest that ended: an apply that is not over hides no failure and is hidden by none. Without such a job the reason SHALL be `awaiting_execution`, and after 20 jobs without success `Applied` is `Unknown`.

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

### Requirement: Evidence for a ready namespace
A namespace SHALL be `ready` only when the namespace is `Active` with the label and owner expected, its quota has exactly the desired limits, and its limit range exists. Quantities SHALL be compared by value, not by spelling.

#### Scenario: Canonical quantities
- **WHEN** 2000 millicores and 1024 MiB were requested and Kubernetes reports `2` and `1Gi`
- **THEN** the quota is `matching`

#### Scenario: Quota edited by hand
- **WHEN** someone raises the quota with `kubectl` after a successful apply
- **THEN** the phase is `drifted` until a pipeline applies `terraform/platform` again

### Requirement: Plan shown with the change
The change of a namespace SHALL report the state of the plan of its merge request: `none`, `running`, `passed` or `failed`.

#### Scenario: Plan failed
- **WHEN** the pipeline of the merge request failed
- **THEN** the plan is `failed`, and the change stays `open` until the owner decides
