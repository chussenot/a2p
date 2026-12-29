# terraform-execution Specification

## Purpose

How GitLab's jobs carry out requested Capacities with Terraform: one state for each, no code from a request, and an end only with proof.

## Requirements

### Requirement: One state per Capacity
Terraform SHALL keep one state for each Capacity of format 2, in the backend of its placement, under its `uid`, which no other Capacity ever has. The failure, the lock or the duration of one execution SHALL NOT keep another Capacity from being planned, applied or removed.

#### Scenario: One of two fails
- **WHEN** one push changes two Capacities and the apply of the first fails
- **THEN** the second is applied, the job ends as failed, and only the first Capacity is `failed`

#### Scenario: Lock that remains
- **WHEN** a killed job left the lock of a Capacity
- **THEN** its execution fails with a message that says so as long as a job could still hold the lock, the next one afterwards releases it and goes on, and others are applied meanwhile

#### Scenario: Release that never ends
- **WHEN** a release takes the whole time of the scheduled job on each day
- **THEN** the job ends before GitLab stops it, gives back its locks, publishes what it has, and begins with others on another day

#### Scenario: Name that had another owner
- **WHEN** the release of a Capacity failed, and a file of another Capacity with the same kind and name is merged
- **THEN** its execution touches nothing of the first one, and fails when a resource of the first one is in its way

### Requirement: A request brings data and no code
A job for Capacities SHALL read from the repository of requests only their JSON files. Root modules, providers and the program SHALL come from its image, whose name in the definition of the jobs has a hash of its content. A file SHALL be checked before Terraform starts, and its values SHALL reach Terraform as values of variables only.

#### Scenario: Branch with other jobs
- **WHEN** a branch made with a2p's token has another pipeline file, or a Terraform file beside the request
- **THEN** the jobs of the merge request are those of the protected branch `pipelines`, and nothing of these files is executed

#### Scenario: Expression in a value
- **WHEN** a file of `main` has the value `${file("/etc/passwd")}`
- **THEN** the file is refused, and with the check switched off Terraform takes it as text

### Requirement: The pipeline is out of a2p's reach
The definition of the jobs SHALL be where a2p's account cannot write. Variables of a pipeline SHALL NOT be overridable, and nobody SHALL be able to make a tag. No job that runs code of a branch SHALL be made for a2p's account. The runners SHALL serve the project of requests only. A newer commit SHALL NOT cancel a pipeline of `main`.

#### Scenario: Two merges in quick succession
- **WHEN** two requests are merged within a second, and the pipeline of the first still waits
- **THEN** both are applied

#### Scenario: Code for the platform from a2p's account
- **WHEN** a merge request of a2p's account changes a file of `terraform/platform`
- **THEN** nothing of that file is executed: the plan has the code of `main` and, of the branch, only the JSON files of `terraform/platform/capacity`

#### Scenario: Another project
- **WHEN** a job of another project of the same GitLab asks for the tag of the runner that applies
- **THEN** no runner takes it

#### Scenario: Pipeline of a request
- **WHEN** a2p opens a merge request for a Capacity of Terraform
- **THEN** it has a pipeline from the branch `pipelines`, though a2p's token can neither commit to that branch nor delete it

### Requirement: Tokens of a job are for one placement and one command
An identity token that a job can exchange in a cloud SHALL name, in its audience, one placement and whether the job plans or applies. The definition of the job SHALL set it. Its subject SHALL begin with the number of the project whose job runs, not with a path, which can have been another project's, and SHALL say whether the branch is protected. A job SHALL have no token for a placement whose Capacities it does not handle.

#### Scenario: Token of a scheduled look
- **WHEN** the claims of the token of a `refresh` job are read
- **THEN** its audience is the one for planning in this placement, though the job runs on protected `main`

#### Scenario: Project at a path that another one had
- **WHEN** `root/a2p` was renamed and a new project has this path
- **THEN** its jobs get tokens, with a subject that differs from that of the former project

### Requirement: An execution converges on the newest main
An execution SHALL bring a Capacity to what the newest `main` says, whatever commit started it. When `main` or the state changed after it read the file, it SHALL begin again and SHALL NOT apply what it had read. It SHALL remove resources only when a merged commit removed the file of this very Capacity; that the file could not be read, or is not there for another reason, SHALL be a failure. What a branch did on its way SHALL NOT count, only what its merge changed on `main`.

#### Scenario: Older pipeline runs last
- **WHEN** a change from 5 to 10 pods and one from 10 to 20 are merged, and the pipeline of the first runs after that of the second
- **THEN** the namespace has 20 pods

#### Scenario: Put back while its release waits
- **WHEN** the job of a release waits for the lock, and the file is put back and its job ends meanwhile
- **THEN** the first job removes nothing

#### Scenario: Two at the same time
- **WHEN** a job has read 10 pods and waits, another one applies 20 that were merged since, and the first goes on
- **THEN** the namespace has 20 pods at the end and never gets 10 again

#### Scenario: Repository that does not answer
- **WHEN** `main` cannot be read during an apply
- **THEN** the execution fails and nothing is removed

#### Scenario: Another id in the same file
- **WHEN** a commit changes the `uid` in a file, with or without its parameters
- **THEN** its plan and its apply fail, and the former Capacity is as it was

#### Scenario: Removed and put back on a branch
- **WHEN** one commit of a merged branch removes the file of a Capacity and a later one puts it back, with the same `uid` or another one, beside a file with any name
- **THEN** nothing of that Capacity is removed

#### Scenario: Unreadable before it was removed
- **WHEN** one commit makes the file of a Capacity unreadable, and a later one removes it
- **THEN** that is its release: it is removed with what its last readable file says

#### Scenario: Copy of a file
- **WHEN** a file with the `uid` of a living Capacity is merged at another path, and removed again
- **THEN** the Capacity can be changed and released as before

#### Scenario: File moved or put back
- **WHEN** a commit moves the file of a Capacity to another path, or a release is reverted before it was carried out
- **THEN** neither the push nor the schedule removes anything

#### Scenario: Main restored from a backup
- **WHEN** `main` is set back to a commit from before a Capacity was made, under a name that was used and released before
- **THEN** the schedule removes nothing of it

#### Scenario: Old job run again after a release
- **WHEN** the owner runs the job of a creation again after the Capacity was released
- **THEN** nothing is made

### Requirement: The plan is on the merge request
A merge request that adds, changes or removes a Capacity of Terraform SHALL have a job that shows Terraform's plan for it, with an identity that can write nothing. The job SHALL compare `main` with what merging would make of it, whatever files GitLab says are changed. It SHALL refuse a file of another engine that a2p did not write. Its state SHALL be reported as the plan of the change, and GitLab SHALL merge nothing whose plan did not succeed.

#### Scenario: Creation
- **WHEN** a merge request adds the first file of a Capacity in the placement `local`
- **THEN** its plan lists the resources that will be made, and no state was written

#### Scenario: Release
- **WHEN** a merge request removes a file
- **THEN** its plan lists the resources that will be destroyed and says what is lost, also when a2p did not write the merge request

#### Scenario: Removal that GitLab does not show
- **WHEN** the history of a branch says that it knows the file of another agent's Capacity and lacks it, so that its merge would remove the file though no commit and no diff does
- **THEN** the plan names that Capacity, fails, and the request cannot be merged

#### Scenario: File that another engine would take over with
- **WHEN** a merge request adds a manifest below `capacity/` whose name, place or content is not what a2p writes, and in it the `uid` of a Capacity of Terraform
- **THEN** the job names the file and fails

#### Scenario: Title that asks for no pipeline
- **WHEN** a merge request with `[skip ci]` in its title is merged
- **THEN** it is applied like any other

### Requirement: A release that has not ended is tried again
A release SHALL remove what holds data before the settings that protect its content, which SHALL stay in force until it is gone; a lock that only keeps it from being deleted SHALL be taken off by the release and no other execution. A release that has not ended SHALL be applied again on a schedule, and named in the log, until it has.

#### Scenario: Still refused after two days
- **WHEN** the provider refused the deletion on two days
- **THEN** the phase is `failed` with `release_failed` and not `unknown`, and the scheduled job succeeded for the others

#### Scenario: Provider refuses
- **WHEN** the provider refuses to delete a resource, and it can be deleted the next day
- **THEN** encryption, access and expiry are as they were in between, the Capacity is `failed` with `release_failed`, and it is `released` after the next schedule without a person

### Requirement: An execution publishes evidence
After an apply, whether it succeeded or not, the job SHALL publish one document per Capacity with the revision it read, its outcome, begin and end, and for each resource whether it matches, differs or is absent, and whether it works, from the provider's answer after the apply. The document SHALL have a versioned schema and SHALL hold no attribute, no secret and no detail of an error.

#### Scenario: Apply that stops half way
- **WHEN** the namespace is made and the quota is refused
- **THEN** the document has the outcome `failed`, the namespace `matching` and the quota `absent`, and the phase is `failed` with the reason `partially_applied`

#### Scenario: Resource that exists and does not work
- **WHEN** a resource is as its file says and its provider reports it as stopped
- **THEN** the document has it as `matching` and `broken`, and the phase is `degraded`

#### Scenario: Document in the repository
- **WHEN** the repository has a file where the job writes its documents
- **THEN** the job does not publish it

#### Scenario: Look beside an apply
- **WHEN** a scheduled look began before an apply of the same Capacity ended, and its document says `different`
- **THEN** it does not count, and the phase follows from the document of the apply

#### Scenario: Sensitive value
- **WHEN** a root module has a sensitive variable, and an attribute that the provider marks as sensitive
- **THEN** neither value is in the document, in another artifact, or in the log

#### Scenario: Document that a2p does not understand
- **WHEN** the document has another schema or names another Capacity
- **THEN** `Applied` is `Unknown` with the reason `execution_unknown`, and nothing is concluded from it

### Requirement: What exists is looked at on a schedule
A scheduled pipeline SHALL compare every Capacity of Terraform with its file and publish the evidence, without changing anything. A resource that was changed or removed outside Git SHALL be found by it.

#### Scenario: Changed by hand
- **WHEN** a resource was changed by hand and the schedule has run
- **THEN** the document says `different`, the Capacity is `drifted`, and the resource is as it was changed

### Requirement: New versions of a root module change nothing by themselves
The file of a Capacity SHALL name the version of its root module. A version that was used SHALL never change, and SHALL be in the image as long as a file names it. A new image SHALL change no Capacity and SHALL NOT make one `drifted`.

#### Scenario: New version in the image
- **WHEN** an image with a second version of the root module of `namespace` is taken into use, and the schedule has run
- **THEN** every namespace is `ready` as before, with the first version

#### Scenario: Version that is not there
- **WHEN** a file names a version that the image does not have
- **THEN** its execution fails with a message that says so, and nothing is changed or removed

### Requirement: The end needs proof
`released` SHALL need a document that says that this Capacity ended. The program SHALL write that only when its state has nothing left and the provider, asked by name, has nothing that belongs to it. A state that is missing or empty SHALL NOT be enough. The end SHALL be kept with the state, under the `uid`, and each scheduled run SHALL publish it again under the `uid`.

#### Scenario: State lost before the release was applied
- **WHEN** the state of a Capacity is lost, and its release is merged and executed
- **THEN** what exists is found and removed, and only then the phase is `released`

#### Scenario: Never applied
- **WHEN** a creation and its release are both merged before a job looked at the first, or the file was refused by every job
- **THEN** the release ends as `released`, and the name is free

#### Scenario: Name used twice
- **WHEN** a Capacity ended, a later one with its kind and name is released, and the provider refuses
- **THEN** the phase of the later one is `failed`, whatever is still published about the former one, and the name is not free

#### Scenario: File put back after the end
- **WHEN** a person puts the file of a Capacity that ended back on `main`
- **THEN** its execution fails with a message that says so, and nothing is made

#### Scenario: Killed before it said so
- **WHEN** the job of a release is killed after it removed everything
- **THEN** the phase is `released` after the next schedule

#### Scenario: a2p away for days
- **WHEN** a release failed, ended by the schedule on the next day, and a2p looks again three days later
- **THEN** the phase is `released`

### Requirement: What an interrupted execution left is taken over
When a resource of a Capacity exists at the provider and is not in its state, an execution SHALL take it over if it has the `uid` and the owner of the Capacity and is in its placement. Otherwise the execution SHALL fail and change nothing. This SHALL need no input of a person but the start of a job.

#### Scenario: Job killed during an apply
- **WHEN** the pod of the job is killed after the namespace was made and before the state was written, and the owner runs the job again after the limit of a job
- **THEN** the Capacity is `ready`, nothing was made twice, and no other was touched

#### Scenario: File with the id of another Capacity
- **WHEN** a merged file has the `uid` of a namespace of another agent
- **THEN** its execution fails, and that namespace keeps its owner

#### Scenario: Something else has the name
- **WHEN** a namespace with the name of the Capacity exists without its `uid`
- **THEN** the execution fails with a message that says so, and that namespace is as it was

### Requirement: What holds data is made once
While the file of a Capacity is on `main`, an execution SHALL NOT delete or replace a resource that its root module names as holding data, and SHALL NOT make one again that existed and was deleted outside Git. It SHALL fail with a message that says so. One that exists although its creation was reported as failed SHALL be kept and completed.

#### Scenario: Creation interrupted after the resource was there
- **WHEN** the provider made a resource that holds data and the engine recorded its creation as failed
- **THEN** the next execution keeps it, makes what is missing, and the Capacity becomes `ready`

#### Scenario: Deleted by hand, then a pipeline for another Capacity
- **WHEN** a namespace was deleted by hand, and the owner starts a pipeline that applies every file
- **THEN** it is not made again, its Capacity is not `ready`, and the others are applied

#### Scenario: Release reverted after it removed everything
- **WHEN** the job of a release removed everything and was killed before it could say so, and a person puts the file back
- **THEN** its execution fails with a message that says so, and nothing is made

#### Scenario: Version that would replace it
- **WHEN** a new version of a root module would replace the resource
- **THEN** the plan on the merge request fails, and so does the apply if it is merged

### Requirement: What is in use is not removed
While a file on `main` names a Capacity as its service or its namespace, the plan and the apply of its removal SHALL fail with a message that says which one, and remove nothing. This SHALL NOT depend on a2p, which refuses such a release already when it is requested.

#### Scenario: Removed by hand while it is used
- **WHEN** a merge request that a2p did not make removes the file of a namespace that an attachment on `main` names
- **THEN** its plan fails, and when it is merged the namespace stays and the execution is `failed`, until the attachment is released and the next schedule ends it

### Requirement: The place is the one that was meant
The file of a Capacity in a cloud SHALL state account and region. Before it plans or removes anything, the program SHALL compare them with what the pipelines know of the placement and with the account that its identity has, and SHALL fail when one differs.

#### Scenario: Wrong line about a placement
- **WHEN** the pipelines' list of placements gives one the account or the region of another, and a release is merged
- **THEN** the execution fails with a message that names both, nothing is removed, and the phase is not `released`
