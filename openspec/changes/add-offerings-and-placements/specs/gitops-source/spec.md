# gitops-source

## MODIFIED Requirements

### Requirement: GitLab is Argo CD's only source
Every Application of the platform SHALL read the branch `main` of `root/a2p` through GitLab's Service inside the cluster. A requested one of format 2 SHALL read the repository and the revision that its placement stated when it was made. No Application SHALL read a checkout, GitHub or a process of the machine, and no step SHALL be needed between the merge and the reconciliation.

#### Scenario: Merged request
- **WHEN** a merge request that adds, changes or removes a requested group or cache is merged
- **THEN** Argo CD applies it, and nobody ran a command on the machine

#### Scenario: Machine restarted
- **WHEN** the machine restarts and only the cluster's container comes back
- **THEN** every Application compares with GitLab again without any other process
