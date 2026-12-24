# Spec Delta

## Purpose

How a change accepted on GitLab's main reaches the kinds that Argo CD applies from the main checkout, and how the server tells an undelivered change from one that is being applied or has failed.

## ADDED Requirements

### Requirement: Argo CD keeps reading the checkout
Argo CD SHALL keep reading the main checkout. Bringing GitLab's `main` into it SHALL stay an act of the owner, with the command of `capacity-requests`. The server SHALL neither do it nor ask Argo CD to synchronise.

#### Scenario: Merged and not delivered
- **WHEN** a merge request is merged in GitLab and the checkout was not updated
- **THEN** no resource changes, and the phase stays `provisioning` with the reason `awaiting_execution`

### Requirement: Delivery is observed from revisions
A change SHALL count as delivered when the revision that the parent Application compared contains the last commit of `main` that touched the Capacity's file, and as executed when its last synchronisation covered that commit. Containment SHALL be read from GitLab's history, not from dates.

#### Scenario: Delivered, synchronisation under way
- **WHEN** the compared revision contains the accepted commit and the last synchronised one does not
- **THEN** the reason is `executing`

#### Scenario: Checkout ahead of GitLab
- **WHEN** the compared revision is a commit GitLab does not have, because the owner committed in the checkout and did not send the branch to GitLab, and the resources do not match
- **THEN** `Applied` is `Unknown` and the phase is `unknown` with the reason `execution_unknown`

#### Scenario: Checkout ahead, resources in place
- **WHEN** the compared revision is a commit GitLab does not have, and the resources match and work
- **THEN** the phase is `ready` and `Applied` is `Unknown`

### Requirement: Synchronisation failure
The execution SHALL count as failed when the parent Application reports an error that prevents the comparison, in which case the delivery cannot be known, or when the last operation covered the change and failed. An error about another resource SHALL NOT fail a Capacity whose resources match.

#### Scenario: Object refused by the cluster
- **WHEN** Argo CD cannot apply the Capacity's object
- **THEN** the phase is `failed` with the reason `execution_failed` and Argo CD's message about that object

#### Scenario: Error that concerns another Capacity or the whole Application
- **WHEN** the operation failed or the comparison is impossible, and Argo CD gives no message about this Capacity's object
- **THEN** the message of `Applied` is a fixed text that names no other object, and Argo CD's own is logged

#### Scenario: Retry succeeds
- **WHEN** Argo CD retries and succeeds
- **THEN** the phase follows the evidence without any action of the agent

### Requirement: Argo CD not answering
When the parent Application does not exist or cannot be read, `Applied` SHALL be `Unknown` with the reason `argocd_unavailable`. The phase SHALL then be decided from the resources alone when they match.

#### Scenario: Application missing
- **WHEN** the parent Application was removed and the resources do not match
- **THEN** the phase is `unknown` with the reason `execution_unknown`

### Requirement: Requested Capacity is kept apart
What agents request SHALL be applied by an Application that applies nothing else. A request that cannot be applied or does not become healthy SHALL NOT delay the resources written by hand, another agent's Capacity, or the end of `scripts/platform.sh up`.

#### Scenario: One broken request
- **WHEN** the provider refuses one agent's Capacity and another agent's is merged and delivered
- **THEN** the second becomes `ready`, and the platform's other Applications stay healthy

#### Scenario: Last Capacity released
- **WHEN** the only Capacity of a kind is released, merged and delivered
- **THEN** it is removed, and the Application has no error
