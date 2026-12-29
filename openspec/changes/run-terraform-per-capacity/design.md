# Design

Decision: [ADR-0020](../../../docs/explanation/decisions/0020-terraform-per-capacity.md). Facts about Terraform and GitLab: [Engines and clouds](../../../docs/explanation/run-plane/clouds.md#terraform).

## The file

`capacity/terraform/<placement>/<kind>/<name>.json`:

```json
{"format": 2, "kind": "namespace", "name": "team-a", "uid": "cap-…", "owner": "agt-…",
 "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}, "settings": {"root_module": 1}}
```

For a cloud it also has `target`, the account and the region of the placement as a2p knows it.

`uid` is the id of the Capacity (`add-offerings-and-placements`); another one of the same name later has another. It is what the state is kept under, and resources whose name must be unique in the world have a part of it in their name. The import takes it from the file, so it survives the loss of the database. `root_module` is the number of the root module's version, a setting that every offering of this module has. The image has every version that is in use, and one that was used never changes. So a new image changes no Capacity, and a new version reaches one by a commit that changes its file. The request is not in the file, because the
same Capacity must give the same bytes: the commit has it.

## The program

`a2p-terraform` is written in Go, in this repository, so that the document it writes and the one the module reads are one type. It gets nothing from the branch but JSON files:

| Command | Job | Identity | For |
|---|---|---|---|
| `plan` | Merge request | plan | The files that the merge would change on `main`, by `git merge-tree`: not what the branch changed, which can be less. Prints Terraform's plan. Writes nothing. For every merge request, whichever engine it is for and whatever it seems to change, it also looks for a `uid`, or a kind and name, that is there twice |
| `apply` | Push to `main` | apply | The files that the push changed, each as it is on the *newest* `main`. In a pipeline that a person started, which has no push: every file |
| `finish` | Schedule on `main` | apply | Every `uid` whose file a commit took off `main`, by its history, and that is not there now: it goes on with each release that has not ended, whether or not there is a state, and writes a document for all, those that ended long ago too. Nothing looks for a state without such a commit, and nothing touches one |
| `refresh` | Schedule on `main` | plan | Every file of `main` |

What it must know of a placement, which is the backend, the provider's settings and the roles, is in the pipeline file, as an input of the template that is included once for each placement: a job knows its own placement only. It has no secret, and a2p's token cannot read it. `{uid}` in the backend becomes the id of the Capacity; without it the program refuses to work, because every Capacity would have the same state:

```json
{"provider": "kubernetes", "account": "", "region": "", "terraform": {
  "backend": {"kubernetes": {"namespace": "terraform", "secret_suffix": "{uid}-state"}}, "provider": {"kubernetes": {}}}}
```

 Before anything else, the program compares the file's `target` with the account and the region there, and with the account that its identity really has. Otherwise a wrong line about a placement would look like a place in which nothing exists: a release would be said to have ended, and a file that stays would get a second, empty database.

For one Capacity, `apply` does:

1. **Read.** `git fetch origin refs/heads/main`, by its full name, because a tag can be called `main` too. `git ls-tree` says whether the file is there. If it is, read it and check it with the types of a2p. If it is not, or a later file is there with another `uid`, find the merged commit that *deleted* the file with this `uid`, and read its last version from the parent of that commit. No such commit: an error, and nothing is destroyed. So neither a failed `git` command nor a `main` that was restored from an old backup looks like a release. A commit that changes the `uid` in a file, instead of deleting the file first, is refused by `plan` and `apply`, because it would be the silent end of one Capacity. Nothing is removed while any file under `capacity/` has the `uid`, so a file that was moved or put back is no release; and only the first-parent history of `main` counts, not what happened inside a merged branch. A `uid` keeps the path it had first: a file of the same `uid` somewhere else is refused, until it is moved back. Refused is also a file whose `uid`, or whose kind and name, a second file under `capacity/` has, whichever engine it is for.
2. **Write.** An empty directory gets `main.tf.json`, whose text does not depend on the request but for the source of the root module, `/modules/<provider>/<kind>/<root_module>`, and the key of the backend, which is the `uid`; the outputs `capacity` with kind, name and owner, `health` of the root module, and later `ended`; `terraform.tfvars.json` with the value of the only variable, an object `capacity` that has all a root module can need (`uid`, `owner`, `kind`, `name`, `resource_name`, `placement`, `account`, `region`, `parameters`, `settings`, `releasing`) and of which it declares what it uses; and the lock file of the image. Terraform does not evaluate values in the second file. Tried with 1.17.3: `${file("…")}` stays text there, and is evaluated in the arguments of a module.
3. **Ask** the provider, always, with `find` (see [the root module](#a-root-module)): what exists, whose it is, and in which account the job is. When something exists that is not in the state, and has this `uid` and this owner, an `import` block takes it over in the next step: a job that was killed, or a state that was lost, left it. With another `uid` or another owner the execution fails, also when the state has it: somebody else may have the name since. A release leaves such a one alone when the state does not have it. A file on `main` whose state says `ended` fails too: a Capacity ends once, and whoever puts its file back needs a new request.
4. **Plan.** `terraform init -plugin-dir=/providers -lockfile=readonly`, `terraform plan -out`, without a lock. While the file is on `main`, the plan is refused when it would delete or replace a resource of `data`, or make one again that the state has known and somebody deleted. When a call after the creation of a resource failed, Terraform marks it as tainted and would replace it: `apply` takes the mark off a resource of `data` before it plans, and the plan of a merge request says nothing against it. Found with a bucket whose tags could not be read back.
5. **Look again.** Fetch `main` once more. When the file is not the one of step 1, begin again.
6. **Apply the plan.** When somebody has the lock: one that is older than a job can live, by the limit in the job's definition, belongs to a job that was killed, and is released; for another one the program waits ten minutes, tries every ten seconds, and does step 5 again before each try: a change and its revert in between can leave the state as it was, and the plan would not be stale. Terraform refuses a plan when the state has changed since: "Saved plan is stale". Then begin again, at most five times.
   Before anything of a release is removed, the plan has written the output `ending` into the state. From then on nothing of `data` is made again, also when the job was killed before it could write `ended`.
7. **Compare.** `terraform plan -out`, `terraform show -json`: from `resource_changes`, *no-op* is `matching`, *update* and *replace* are `different`, *create* is `absent`; *delete*, which is what a resource gives that is still there after a release, is `different`; from the output `health` of the root module, the health of each resource.
8. **Write** `evidence/<uid>.json` for what was applied last. The plan files are removed. Then the next Capacity, whatever happened. Without `main`, or with a file that does not say which Capacity it is of, there is no document: a2p has the status of the job.

The job's exit code is that of the worst. Artifacts are kept `when: always`, readable by developers of the project: those of `apply` for ever, because nothing else says whether the accepted commit was carried out, and a drift that a look finds a year later is told from a failure by it; those of the schedule 30 days.

`plan` does steps 1 to 4 without `main`'s second look. A state of the backend `kubernetes` that does not exist yet would be written by a mere plan, which the plan identity may not do: the program looks for the state's Secret first, and plans a creation with an empty local state.

`refresh` does 1 to 4 and 7 with `-lock=false`, and changes nothing. It is one job until there are a thousand Capacities; then its parts are named `refresh <placement> 1/4` and so on, and a Capacity belongs to the one that a hash of its id gives.

### A root module

`root.json` says what the program has to know of it:

```json
{"data": ["aws_s3_bucket.this"], "forget": ["aws_s3_bucket_versioning.this"], "prepare": false,
 "loss": "The bucket is removed once it is empty. No object is deleted."}
```

- `data`: what holds something that cannot be made again. Such a resource is made once in the life of a Capacity. When it was lost, the way out is a release and another Capacity, whose owner then knows that it is empty. A change that would replace it is another Capacity too.
- `forget`: settings that end with their resource. If they were destroyed, they would go first, and a resource that the provider refuses to delete would stay without them.
- `prepare`: the module is applied once more before a release, with `releasing` set in its variable, and only to what exists. That is for a lock against deletion, which has to be off before a resource can be removed.
- `loss`: a text that the plan job prints for a removal, whoever wrote the merge request.

Beside it, the directory `find` has a configuration of data sources only. Its output `found` says which of the module's resources exist at the provider by their name, each with the id for an import, its `uid` and its owner; its output `account` says in which account the identity of the job is. What cannot carry a `uid`, such as one member of a bucket's policy, is found by what it consists of, which has the name of a resource that does. It is asked by listing, because reading one that does not exist is an error with some providers, and an error must not look like absence. Tried: `terraform import` of a namespace that does not exist fails in the
same step as any fault of the provider, with a message about a missing identity.

### A release

First the program looks whether a file on `main` names the Capacity as its service or its namespace. Then nothing is removed, and the message says which one.

`main.tf.json` has the backend and the provider, no module, and a `removed` block with `destroy = false` for each address of `forget`. Tried: the plan says *forget* for the setting and *delete* for its resource. When the state has nothing left and `find` finds nothing of this `uid`, the output `ended` is written into the state, in a last apply. Tried: a state can have outputs and no resource. So the end is a fact that is kept,
under a key that no other Capacity ever gets, and it does not depend on an artifact:

| Case | What the job finds | Result |
|---|---|---|
| Released before it was ever applied, or its file was always refused | No state, and the provider has nothing | `ended` |
| State lost | No state, and the provider has it | Taken over, removed, `ended` |
| Creation killed, then released | A state that lacks a resource which exists | The same |
| Never applied, and the job of the release failed before it wrote a state | Its file is in the history of `main` | The next `finish` ends it |
| Job killed after the removal, before its document | An empty state without `ended` | The next `finish` asks and writes it |
| The provider refuses | The state still has it | `failed`; `finish` tries again each day and writes a new document, so that the reason stays fresh |
| Job of a creation, run again after the release | `ended` | Nothing |

`finish` names in its log what is left and does not fail for it: one full bucket is no fault of the others. A release that waits for something, such as objects that expire, ends in this way without a person.

### Why the newest `main`

| Case | With the pipeline's commit | With the newest `main` |
|---|---|---|
| Two merges, the later pipeline ends first | The earlier one puts the old value back | Both apply the newest |
| Retry of an old job | An old value comes back | Converges |
| Released since | The resource is made again | Destroys, or finds nothing |
| Two jobs at the same time | The slower one wins | The second look, also after a wait for the lock, or the stale plan, sends the older one back to step 1 |

The evidence states the revision that was read, which contains that of the pipeline. `Run.Revision` is that one.

## The document

```json
{"schema": 1, "uid": "cap-…", "capacity": "namespace.team-a", "module": "terraform", "placement": "local", "revision": "<commit of main>",
 "action": "apply", "outcome": "succeeded", "ended": false, "began_at": "…", "ended_at": "…",
 "resources": [{"type": "kubernetes_namespace_v1", "name": "this", "state": "matching", "health": "working"}], "message": ""}
```

- `uid` names the document, because a name can have had several Capacities, and `finish` writes one for each. A document of another `uid` than the one that a2p has recorded says nothing about it.
- `ended` is that of the state. Only a document with it says that a release is over.
- `message` is the *summary* of the first error of `terraform … -json`, at most 300 characters, never its detail: details can quote configuration. The log of the job has it, for the people of the project.
- `health` is `working`, `pending` or `broken`. A root module decides it from what the provider reports, for a resource that can exist and not work, such as a database. Without that output, a resource that exists works.
- No attribute of a resource is in it. A test applies a root module with a sensitive variable and output, and searches for the value.
- a2p refuses a document with an unknown schema or member, of another Capacity, or of more than 64 KiB: the execution is then `execution_unknown`, with a line in the log.

## How a2p finds it

Three places can have the newest evidence for a Capacity, and no other: the pipeline of the push that has the accepted commit; the last one that a person started afterwards; and the last scheduled one that ended, there in `refresh` while the file is on `main` and in `finish` once it is gone. The module reads them, the third one only when the others say no success. The first is found however old it is: it is the oldest pipeline of a push that has the commit, among those since the commit was made. A document counts when it is of this `uid` and read a revision with the accepted commit; one of `refresh` only when it also began after the
last apply of this Capacity ended, because one that ran beside it saw half of the work. The latest one of those that count is taken. The name of the job follows from the placement, so this takes at most eight calls an observation: two lists of pipelines, three of jobs, three artifacts. Jobs of a pipeline that has ended are remembered.

| What there is | Execution |
|---|---|
| No pipeline of `main` contains the commit | `awaiting_execution` |
| Its apply job waits | `awaiting_execution` |
| It runs | `executing` |
| It ended, and the document says `succeeded` | Executed. For a release only with `ended`; else `execution_unknown` |
| It ended, and the document says `failed` | Not executed, with its message |
| It ended without a document for the Capacity | From the job: `execution_failed` or `execution_canceled`. A job that succeeded without one is `execution_unknown`, and so is any with a document that a2p cannot use |
| It failed, and a later `refresh` finds everything `matching`, or a later `finish` says `ended` | Executed: it is as `main` says, however it came |
| It failed, and a later `refresh` finds a difference | Not executed, as before: what failed is not a drift |
| It succeeded, and a later `refresh` finds a difference | Executed, and the resources decide: `drifted` |

For `namespace` the resources are read live, as today: the server has that right, and the phase is then seconds old. The document decides about the execution only, and its resources are not compared with the live ones: each observation would say the same again for as long as a drift lasts. For a cloud the document is all there is.

The message of a document is shown to the agent, unless it has the name or the account of a placement: where a Capacity is made is not for agents. Then it is in the log, and the agent reads that the owner has it.

## Age

`Evidence.At` is the time of the oldest part that was not read live; a module that reads all live leaves it out. A placement of the configuration has `evidence_max_age`, from `10m` to `168h`, by default `26h` for a daily refresh. It is a member of the placement and not of `terraform`, because the control plane compares it, by one rule for every module. A document that says `ended` does not age: what is gone stays gone, and a2p may have been away when it was written.

| | Meaning | Reason |
|---|---|---|
| Observation older than 3 minutes | a2p did not look | `observation_stale` |
| Evidence older than its maximum | a2p looked, and the last word of the engine is too old | `evidence_stale` |

`observed_at` of the API is the time of the evidence, so an agent sees the honest one of both.

## The pipeline out of reach

The project `root/a2p` gets the setting `ci_config_path: .gitlab-ci.yml@root/a2p:pipelines`: a branch that only a Maintainer writes and that has nothing but the pipeline. Its file includes the template for `terraform/platform`, and the jobs above. Pipeline variables: nobody may override them. Tags of `root/a2p`: nobody may make them. GitLab cancels a waiting pipeline when a newer commit arrives, by default (read in the database of our 19.7). An apply does only what its push changed, so a canceled one would be a merge that nobody carries out: the setting is off, and the file says `workflow:auto_cancel:on_new_commit: none`.

Not a project of its own, as planned at first: GitLab starts a pipeline only for a user who can read its file, and the service account of a project can be a member of no other one (the first run on the cluster answered 403; read in the source of our 19.7). An account of the instance could, but it would be another author than that of the merge requests that exist. A public project would show the pipeline to everybody. The branch gives the same protection: whoever is a Maintainer of `root/a2p` can change the setting too.

**Nothing is merged without a plan that succeeded** (`only_allow_merge_if_pipeline_succeeds`, and a skipped pipeline counts as none). So a request that somebody has to merge although its plan fails needs an administrator who changes the setting, or a commit on `main`.

**Merges make a merge commit.** With GitLab's fast-forward, each commit of a branch would have been on `main`. A branch that removes a file and puts it back shows nothing in its diff, and would count as a release. The program follows the first parents only, so with a merge commit a request is one step. `scripts/gitlab.sh push` keeps GitLab's `main` a first parent when its commits come back through GitHub. A request that is behind `main` needs no rebase any more either; its files are its own.

A plan of `terraform/platform` runs the code of a branch, by ADR-0005. It is written by people, and a2p's account has no reason to propose any. Its requests of format 1 are data there, and keep their plan: for this account (a rule on `GITLAB_USER_LOGIN`, which cannot be overridden) the job takes the code of `main`, and of the branch only the regular files `capacity/*.json`. The variable says who started the pipeline, not who wrote the commit. So with a stolen token of a2p, a commit on another person's open branch, or a merge request of a2p's account, runs with the plan identity of this
cluster once a person starts a pipeline there, for instance by a rebase, as today. That identity can only read, and states hold no secret; no job of that kind has a token for a cloud. The documentation says so.

**Runners** serve `root/a2p` only and are locked to it. Those of today serve every project of the instance, so that whoever can make a project can use the identity that applies. `scripts/gitlab.sh push` makes them, not Crossplane: a runner of a project needs the number of the project, which the script made too, and a file in Git cannot know. The project takes no runner of the instance.

**What the branch `pipelines` has** comes from the commit that is sent: `.gitlab-ci.yml` and `templates/`. `scripts/gitlab.sh push` sends them before `main`, asks GitLab whether it can read them, and writes the name of the image into the file: its tag is a hash of what the image is built from. Where there is a registry, that is a digest. The same files on another branch have no effect. Once they are merged, the next `push` takes them over: a review must look at them as at any code.

**The schedule** belongs to the administrator, and is made by the same script: once a day, `refresh` and `finish`.

### One audience per placement and command

The project in the token must be the one whose job runs. GitLab's `project_id` is not that: in a pipeline for a merge request between forks it is the project of the branch, so somebody could run a job of their own in a fork and get a token with the number of `root/a2p`. `job_project_id` is, since GitLab 19.5 (read in the source of our 19.7), and `root/a2p` allows no forks.

`sub` has it, because AWS can test nothing else beside `aud`: `scripts/gitlab.sh` sets `ci_id_token_sub_claim_components` to `job_project_id`, `ref_type`, `ref`, `ref_protected`. GitLab's default begins with the path. A path can go to another project, so our GitLab refuses to run a job with an identity token there (`id_token_burned_project_path`, found by the first run on the cluster), and a role that trusts a path would trust whoever has it next. The program prints audience and subject, for whoever writes the trust.

Every job on `main` has the same `sub` in its identity token, so `sub` alone would let a job of one placement take the role of another, and the refresh take the role that applies. GitLab lets the *definition of the job* name the audience, and a cloud can test it: each job gets `aud: a2p:<placement>:<plan|apply>`. Because definitions are out of
reach of a2p and of branches, and a runner gets only the jobs with its tags, a runner of one placement never sees a token for another. The change for each cloud tests both claims.

What this does not separate: whoever controls GitLab itself, or is a Maintainer of `root/a2p`, controls all placements whose roles trust them. The documentation says so. Two parts of a company that must not trust one GitLab need two installations.

## Security

| Attempt | Stopped by |
|---|---|
| A branch changes the jobs | The file is on a branch that only a Maintainer writes |
| A branch has an old base and a new one, and lacks a file that came between: its merge removes the file, and GitLab shows nothing | The plan job runs for every merge request, compares `main` with the result of the merge, and refuses a branch that has merges. Without them there is one base, also when `main` moves later. So a branch is rebased and never gets `main` merged into it. GitLab merges nothing whose pipeline did not succeed |
| `[skip ci]` in the title of a request, which GitLab writes into the message of the merge | The template of that message has the names of the branches and the number only, and no branch can have a space or a bracket. Seen on 2026-12-29: in the title before the plan has begun, it makes GitLab skip the plan, and a request without its plan cannot be merged |
| A branch removes a file and puts it back, so that its diff is empty | Only the first parents of `main` count, and a merge makes a commit |
| A name of two lines, a symbolic link or another repository in the place of a file | Files are read by the id of their content, and only regular ones |
| A file that has the `uid` of another Capacity for a while | The path of a `uid` is the one where `main` first had it |
| Documents that are committed | The job empties their directory first |
| A branch adds a provider or an `external` data source | Nothing of the branch but JSON is read; providers come from the image; `init` has no network |
| A branch of a2p's account changes `terraform/platform` | The plan job for that account has the code of `main` |
| A JSON file with a Terraform expression, `${…}` | It is in `terraform.tfvars.json`, which Terraform does not evaluate; and the text pattern of parameters has no `$` |
| Another project of the same GitLab uses the runners | They are locked to `root/a2p` |
| A tag called `main` | The branch is fetched by its full name; tags are protected |
| A file that names another Capacity's state | The state is that of the `uid`. A file with the `uid` of another Capacity finds a state whose output `capacity` or whose owner is not its own, and is refused |
| An old merge request is opened again and merged after its name had another owner | It has its own `uid`, so another state; what exists under the name has another `uid` and is not touched |
| A job of a fork asks for a token of the project | The trust names the project whose job runs |
| An agent reads evidence of another | It has no account in GitLab; a2p shows only its own |
| The plan identity reads a state with a secret | No secret is in a state: write-only arguments, a rule for root modules, and a test per module that searches the state |

RBAC on the cluster: the state Secrets are in the namespace `terraform`. The plan identity reads them, and the apply identity writes them. Both may list the definitions of custom resources, which the provider asks for before it lists anything (`find`). Nothing else changed.

## Failure and recovery

| What | Seen as | Recovery |
|---|---|---|
| One malformed file | `failed` for that one | Another request, or a corrected file |
| A release takes all the time of a job | The program ends after nine tenths of the job's limit, gives back the lock and writes its documents: GitLab would keep none of a job that it stops | `finish` takes the releases in another order each time, so that the others are reached |
| Job killed | `failed`; the lock may remain | The owner runs the job again. After the limit of a job it releases the lock, and takes over what exists |
| Job killed in the milliseconds in which the backend `kubernetes` writes the very first, empty state | `failed`: Terraform cannot release a lock without a state | A person deletes the `Lease` of this `uid` in the namespace `terraform` |
| State lost | Nothing, if all is as `main` says: the refresh asks the provider, finds everything with its `uid`, and says so in its log | None. The next apply takes it over into a new state |
| What holds data was deleted by hand | `drifted`; an apply is refused | A release and a new request. Nothing is made again in silence |
| Under the name exists something else | `failed`, with a message | A person looks. Nothing is changed |
| GitLab loses artifacts | Evidence ages, then `unknown` | The next refresh, or `finish` |
| GitLab is restored from a backup | Files that came later are gone, without a commit that removed them | Nothing is destroyed. The files are put back |

There is no job that takes a name or an address from a person: nobody can override variables, and nothing above needs it.

## Migration and compatibility

- Without an offering for `namespace` in the configuration nothing changes: format 1, shared state, today's job. The local platform declares one, so new namespaces have format 2.
- A living namespace of format 1 stays so until it is released: moving a resource between states needs `import` and `state rm`, for no gain.
- Both formats have the same resources, so attachments and answers are the same.
- Way back: remove the offering; new namespaces are of format 1 again. The module keeps reading format 2.

## Tests

The program with real Terraform, the real provider for Kubernetes and the real root module, against a stand-in for the API and for the backend, so that a test can refuse a call or let something happen before it: apply, change, removal with something to forget, failure of one of two, a sensitive value, a killed process with a lock that is too old, a resource that exists without a state, an expression with the check of files switched off, a tag called `main`, a `git` that fails, and two applies of which the slower one read `main` first. Conformance for format 2. The table of executions, row by row. Cluster: the scenario `terraform`.

## Acceptance

1. Two namespaces of two agents merged together: one has a file that the cluster refuses. The other is `ready`; the first is `failed` with the message.
2. Pipelines of two merges for one namespace, in the wrong order and at the same time: the newest values stay.
3. A creation and its release are merged before the first job runs; a state is deleted before a release; a job is killed after it made the namespace. Each Capacity ends as `released`, or becomes `ready`, without a person doing more than starting a job.
4. A branch of a2p's account with another `.gitlab-ci.yml`, and an `external` data source both beside a request and in `terraform/platform`: nothing of it runs. Its merge request has the pipeline of the branch `pipelines`.
5. A quota edited by hand is `different` in the next refresh's document, and for a2p at once.
6. Evidence that got too old is `unknown` with `evidence_stale`. Not on the cluster: a2p reads every namespace itself, so its evidence never gets old, and a switch for a test alone would be
   a way to make a2p blind. The tests of the server prove it with a module whose evidence has a time, and `add-object-storage-on-aws` proves it with the first Capacity that a2p cannot read.
7. A namespace of format 1 from before lives, is changed and released beside all this.
