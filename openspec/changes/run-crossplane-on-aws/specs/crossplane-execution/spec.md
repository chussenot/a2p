# crossplane-execution

## ADDED Requirements

### Requirement: A Capacity is one Application of managed resources
A Capacity that Crossplane makes SHALL be delivered as one Argo CD Application, whose chart has every managed resource it needs, in the namespace of its placement. The names in the cloud SHALL be stated in the chart, so that they are known before and found again after a loss of the cluster.

#### Scenario: Cluster built again
- **WHEN** the cluster is lost, a new one applies `main`, and the cloud kept its resources
- **THEN** the managed resources take over what exists, no second bucket is made, and no object is lost

### Requirement: The provider's word counts for the present object
A managed resource SHALL count as working only when its provider reports it as ready and without an error, and has read in the cloud what the file states. An error, a pause, or a report about a former generation SHALL NOT be `ready`. a2p SHALL NOT rest on Argo CD's health of the Application alone.

#### Scenario: Changed a moment ago
- **WHEN** a change was synchronised and the provider has not read its result in the cloud
- **THEN** the phase is not `ready`, though Argo CD reports the Application as healthy

#### Scenario: The cloud refuses
- **WHEN** the provider reports an error for one of the resources
- **THEN** the phase is `degraded` with that error, and the other resources are listed as they are

### Requirement: What is changed by hand is corrected
Crossplane SHALL set back what a chart states when it was changed in the cloud, without a request and without a person. When a resource was deleted in the cloud and made again, a2p SHALL record it as an event, because what it held is lost.

#### Scenario: Protection taken off
- **WHEN** someone turns off the block of public access
- **THEN** it is on again within 15 minutes, and no request was made

#### Scenario: Bucket deleted by hand
- **WHEN** a bucket was deleted by hand and Crossplane made a new one
- **THEN** the history of the Capacity has the event, and `Available` has a message that says that it was made again

### Requirement: A release ends when the cloud has deleted
A Capacity SHALL be `released` only when its Application and its managed resources are gone, and the cluster has the proof that it had all of them, managed by the provider, and removed them. That nothing is there SHALL NOT be proof. While the cloud refuses, the phase SHALL be `failed` with `release_failed` and its message, and what protects the data SHALL stay.

#### Scenario: Storage that is not empty
- **WHEN** the release of a storage with objects is merged
- **THEN** the phase is `failed` with `release_failed`, the message says that it is not empty, public access is still blocked, and it is `released` without another act once it is empty

#### Scenario: Role of another account
- **WHEN** the provider configuration of a placement is changed to a role of another account, and the release of an access is merged
- **THEN** the phase is `failed`, not `released`, and the message names both accounts

#### Scenario: Owner changed in the file
- **WHEN** a merged commit gives the file of a storage another owner
- **THEN** nothing is applied, and a grant for the new owner is refused, also when the file has another `uid` too

#### Scenario: Never made
- **WHEN** AWS refused to make the bucket, and the Capacity is released
- **THEN** it is `released` without a person

#### Scenario: Cluster built again during a release
- **WHEN** a release was merged, the cluster was lost before it was executed, and a new cluster applies `main`
- **THEN** the phase is `failed` with `release_failed`, not `released`, and the name is not free

#### Scenario: Definitions that are not there yet
- **WHEN** a release is merged while a new cluster has the namespace of the placement and not yet the provider's definitions
- **THEN** the phase is never `released` before the resources were taken over and removed

#### Scenario: Cluster that the cloud does not trust yet
- **WHEN** a new cluster has the managed resources, AWS refuses its provider, and a release is merged
- **THEN** the phase is `failed` or `releasing` until AWS trusts it, the bucket and the grants are as they were, and nothing says that they ended

#### Scenario: Provider away
- **WHEN** the provider does not run while a release is applied
- **THEN** the phase is `releasing` until it is back, never `released`

### Requirement: One namespace, one configuration, one role per placement
Each placement SHALL have a namespace with one provider configuration that takes the role of that placement. There SHALL be no configuration for the whole cluster. What it makes for agents SHALL be able to install only the listed managed resources there, and jobs of the charts in another namespace, where no role can change the cloud; neither a configuration nor a Secret. Only the provider SHALL be able to get the token by which the role is taken, and nothing SHALL run in that namespace.

#### Scenario: File with another configuration
- **WHEN** a file on `main` holds a provider configuration, a Secret or an object of another namespace
- **THEN** Argo CD refuses to synchronise it

#### Scenario: Something that runs
- **WHEN** a merged file would install a pod or a job into the namespace of the placement
- **THEN** it is refused

#### Scenario: Role of another placement
- **WHEN** a managed resource of one placement names the configuration of another
- **THEN** it is not found, and nothing is made

### Requirement: Only what is used is installed
Of the providers, only the packages of the used services SHALL be installed, with only the definitions that the charts use activated, and with fixed versions: another one SHALL come with a merged change of the platform, never by itself. A platform without a placement for Crossplane SHALL have none of them.

#### Scenario: New version of a package
- **WHEN** the registry has a new version of a provider
- **THEN** the cluster keeps its own until a change of the platform with the new version is merged

### Requirement: Restoring Git deletes nothing by itself
The documented restore of GitLab SHALL stop the engine that deletes what `main` does not have, until `main` was compared with what the cluster has.

#### Scenario: Older main
- **WHEN** GitLab is restored to a time before a bucket and a grant were made, by the documented procedure
- **THEN** both still exist when Argo CD runs again, and the comparison named their files
