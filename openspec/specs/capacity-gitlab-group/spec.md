# capacity-gitlab-group Specification

## Purpose

The kind `gitlab-group`: a private group in the cluster's GitLab, provisioned by Crossplane from an object that Argo CD applies.

## Requirements

### Requirement: Parameters of a group
The kind `gitlab-group` SHALL have one required parameter, `description`, a text of 1 to 200 characters that starts with a letter or a digit. The group's path and name SHALL be `a2p-group-<name>` and its visibility private.

#### Scenario: Valid request
- **WHEN** an agent requests the kind with the name `data` and a description
- **THEN** the receipt's id is `gitlab-group.data`

#### Scenario: Empty description
- **WHEN** the description is empty or has 201 characters
- **THEN** the outcome is `invalid_parameters` with the path `$.parameters.description`

### Requirement: File of a group
The desired state SHALL be `platform/a2p-groups/<name>.json`, one Crossplane `Group` object named `a2p-group-<name>` in the namespace `a2p-groups`, with the owner as the annotation `a2p.chussenot.github.io/owner`. It SHALL let Crossplane go once GitLab has scheduled the removal, like the groups written by hand.

#### Scenario: Beside the groups written by hand
- **WHEN** a group is requested, changed and released
- **THEN** the files and the groups written by hand do not change

### Requirement: Evidence for a ready group
A group SHALL be `ready` only when the object's description, path, visibility and owner are those desired, its condition `Synced` is `True` for the object's current generation, and its condition `Ready` is `True`.

#### Scenario: Object applied, group not created
- **WHEN** the object matches and has no condition yet
- **THEN** the phase is `reconciling`

#### Scenario: Condition of an earlier generation
- **WHEN** the object was changed and `Synced` was observed for the generation before
- **THEN** the phase is `reconciling`, not `ready`

#### Scenario: Provider refused by GitLab
- **WHEN** `Synced` is `False` for the object
- **THEN** the phase is `degraded` with Crossplane's message

#### Scenario: Deletion under way
- **WHEN** the file is on `main` and the object is being deleted
- **THEN** the resource is `different`

### Requirement: End of a release
A group SHALL be `released` when Crossplane's object is gone. The answer SHALL say that GitLab keeps the group, renamed, until the date of its own removal, which the server does not see. The same name SHALL be requestable again at once.

#### Scenario: Released group
- **WHEN** a release was merged, delivered and applied
- **THEN** the phase is `released` and the message of `Available` states GitLab's delay

#### Scenario: Same name again
- **WHEN** the name is requested again after `released`, merged and delivered
- **THEN** the new group is `ready` while GitLab still holds the old one
