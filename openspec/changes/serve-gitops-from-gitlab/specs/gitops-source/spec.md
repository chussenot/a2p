# gitops-source Specification

## Purpose

What Argo CD applies and from where: the `main` of the cluster's own GitLab, read directly, from the first start of an empty cluster to the observation of each accepted change.

## ADDED Requirements

### Requirement: GitLab is Argo CD's only source
Every Application of the platform SHALL read the branch `main` of `root/a2p` through GitLab's Service inside the cluster. No Application SHALL read a checkout, GitHub or a process of the machine, and no step SHALL be needed between the merge and the reconciliation.

#### Scenario: Merged request
- **WHEN** a merge request that adds, changes or removes a requested group or cache is merged
- **THEN** Argo CD applies it, and nobody ran a command on the machine

#### Scenario: Machine restarted
- **WHEN** the machine restarts and only the cluster's container comes back
- **THEN** every Application compares with GitLab again without any other process

### Requirement: An empty cluster starts by itself
`scripts/platform.sh up` SHALL bring an empty cluster to the state where every Application reads GitLab. It SHALL apply GitLab's manifests itself only while GitLab's Deployment is missing or not available. Argo CD SHALL then adopt those objects and be their only owner.

#### Scenario: Empty cluster
- **WHEN** `up` runs on a cluster with nothing in it
- **THEN** it ends with 0, every Application is synced from GitLab, and GitLab's pod was not restarted by the adoption

#### Scenario: GitLab works
- **WHEN** `up` runs and GitLab's Deployment is available
- **THEN** it does not apply GitLab's manifests

#### Scenario: GitLab broken by a commit
- **WHEN** a commit on GitLab's `main` made its Deployment unavailable
- **THEN** `up` applies the files of the checkout, and GitLab answers again so that the commit can be corrected

### Requirement: Argo CD has a read-only identity of its own
Argo CD SHALL authenticate with a deploy token of the project whose only scope is `read_repository`. It SHALL be kept in a Secret in `argocd` and nowhere else: not in git, a URL, a log, an argument of a command or an annotation. Neither the server's token nor the administrator's SHALL be given to Argo CD.

#### Scenario: Token used to write
- **WHEN** the token is used to push, or to call GitLab's API
- **THEN** GitLab refuses

### Requirement: The credential is renewed without a gap
`scripts/gitlab.sh argocd` SHALL replace the token and delete the former one only after Argo CD compared with the new one. The token SHALL expire after 90 days, `scripts/platform.sh status` SHALL show when, and `up` SHALL replace one that is missing, not active or within 30 days of its end.

#### Scenario: Rotation
- **WHEN** the command runs on a working platform
- **THEN** Argo CD keeps reconciling, and the former token is refused afterwards

#### Scenario: Token revoked
- **WHEN** the token was revoked in GitLab
- **THEN** nothing in the cluster is removed, `status` shows that the comparison is old or failed, and the command makes Argo CD work again

#### Scenario: New token does not work
- **WHEN** Argo CD cannot compare with the new token within 3 minutes
- **THEN** the command exits with 1 and the former token was not deleted

### Requirement: A merge is applied within two minutes
Argo CD SHALL ask GitLab for changes, without a webhook, so that a merged change is applied within 120 seconds on a platform that works. It SHALL correct what was changed by hand and remove what was removed from `main`, also when nothing requested is left.

#### Scenario: Last requested cache removed
- **WHEN** the only file of `platform/a2p-caches` is removed on `main`
- **THEN** the cache is removed and the Application has no error

#### Scenario: Changed by hand
- **WHEN** an object that Argo CD applies is changed in the cluster
- **THEN** it is set back to what `main` says

#### Scenario: Two merges at once
- **WHEN** two requests are merged within one period
- **THEN** both are applied

### Requirement: GitLab's absence changes nothing
While GitLab does not answer, or refuses the credential, no applied object SHALL be removed. Reconciliation SHALL resume without an action once GitLab answers.

#### Scenario: GitLab stopped and started
- **WHEN** GitLab is stopped for longer than Argo CD's grace period and started again
- **THEN** the requested resources stayed, and a request merged afterwards is applied

### Requirement: GitHub's main goes to GitLab by a merge
`scripts/gitlab.sh push` SHALL bring GitHub's `main` into GitLab's `main` and keep every accepted request that GitLab has. Nothing SHALL go the other way. A conflict SHALL send nothing and name the files.

#### Scenario: Both sides moved
- **WHEN** a request was merged in GitLab and a pull request on GitHub
- **THEN** after the command GitLab's `main` contains both, and running it again changes nothing

#### Scenario: Conflict
- **WHEN** both sides changed the same lines
- **THEN** the command exits with 1, names the file, and GitLab's `main` did not move

### Requirement: A new GitLab cannot erase what was requested
`up` SHALL NOT register a project whose `main` lacks the file of a requested resource that lives in the cluster. `scripts/gitlab.sh backup <file>` SHALL write GitLab's `main` to a file from which a new GitLab can be filled.

#### Scenario: GitLab lost its volume
- **WHEN** GitLab is built again while a requested cache runs, and `up` is run
- **THEN** it exits with 1, names the cache, says how to send the backup, and the cache still runs

#### Scenario: Filled from the backup
- **WHEN** the backup was sent first
- **THEN** `up` ends with 0 and the cache was never removed

### Requirement: Delivery is observed from revisions
A change SHALL count as delivered when the revision that the parent Application compared contains the last commit of `main` that touched the Capacity's file, and as executed when Argo CD, having compared such a revision, reports the Capacity's own object as synchronised, or as gone after a removal. Containment SHALL be read from GitLab's history, not from dates.

#### Scenario: Merged and not seen yet
- **WHEN** a merge request is merged and Argo CD has not compared that revision yet
- **THEN** the phase is `provisioning`, or `releasing`, with the reason `awaiting_execution`

#### Scenario: Synchronisation under way
- **WHEN** the compared revision contains the accepted commit and the Capacity's object is not synchronised yet
- **THEN** the reason is `executing`

#### Scenario: Another Capacity is being synchronised
- **WHEN** a Capacity is `ready` or `released`, and a later synchronisation for another one runs or fails
- **THEN** its phase and its `Applied` do not change

#### Scenario: Revision GitLab does not have
- **WHEN** the compared revision is not in GitLab's history, because GitLab was built again
- **THEN** `Applied` is `Unknown`, and the phase is `ready` when the resources match and work, else `unknown` with the reason `execution_unknown`

### Requirement: Synchronisation failure
The execution SHALL count as failed when the parent Application reports an error that prevents the comparison, in which case the delivery cannot be known, or when the last operation covered the change and failed for this Capacity's object or as a whole. An error about another resource SHALL NOT fail a Capacity whose resources match.

#### Scenario: Object refused by the cluster
- **WHEN** Argo CD cannot apply the Capacity's object, even if it is going to retry
- **THEN** the phase is `failed` with the reason `execution_failed` and Argo CD's message about that object

#### Scenario: Error that concerns another Capacity or the whole Application
- **WHEN** the operation failed or the comparison is impossible, and Argo CD gives no message about this Capacity's object
- **THEN** the message of `Applied` is a fixed text that names no other object, and Argo CD's own is logged

#### Scenario: Retry succeeds
- **WHEN** Argo CD retries, with the owner's correction if there is one, and succeeds
- **THEN** the phase follows the evidence without any action of the agent

### Requirement: Argo CD not answering
When the parent Application does not exist or cannot be read, `Applied` SHALL be `Unknown` with the reason `execution_unknown` and a message that names Argo CD. The phase SHALL then be decided from the resources alone when they match.

#### Scenario: Application missing
- **WHEN** the parent Application was removed, the file is on `main` and the resources do not match
- **THEN** the phase is `unknown` with the reason `execution_unknown`

### Requirement: Requested Capacity is kept apart
What agents request SHALL be applied by an Application that applies nothing else. A request that the provider refuses, or that does not become healthy, SHALL NOT delay another agent's Capacity. No request SHALL delay the resources written by hand or the end of `scripts/platform.sh up`.

#### Scenario: One broken request
- **WHEN** the provider refuses one agent's Capacity and another agent's is merged
- **THEN** the second becomes `ready`, and the platform's other Applications stay healthy

#### Scenario: Platform removed with a Capacity
- **WHEN** `scripts/platform.sh down` runs while a requested Capacity exists
- **THEN** the Capacity is removed while its provider still runs, and the command ends without an error
