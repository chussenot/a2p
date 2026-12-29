# Proposal

## Why

Terraform applies everything that agents requested from one state, in one job. A malformed file or a slow resource of one agent stops all others. The code that runs is on the branch, so a plan job executes whatever a branch says: acceptable while its identity only reads the local cluster, not
when it holds a role in a cloud. And a2p learns from a job only that it ended. This change makes Terraform ready for accounts and projects, and proves it with namespaces, before any cloud.

## What Changes

- One state per Capacity, in the backend of its placement.
- The jobs run a program, `a2p-terraform`, from an image that also holds the root modules and the providers. A request is a JSON file and nothing else.
- The definition of the pipeline moves to a GitLab project that a2p's account can read and not write.
- What a killed job or a lost state left is taken over; what holds data is made once and never replaced; an end is proven at the provider.
- After each apply, and on a schedule, the job writes *evidence*: a document of what matches, differs or is absent, without a secret. a2p reads it through GitLab's API.
- Evidence has a date of its own. When it is older than its placement allows, the phase is `unknown`.
- The kind `namespace` gets a second format, used when an offering says so. Existing namespaces stay in the shared state.

## Capabilities

### New Capabilities

- `terraform-execution`: how one Capacity is planned, applied, removed and looked at, by whom, and what is published.

### Modified Capabilities

- `capacity-lifecycle`: evidence that is dated can make a Capacity `ready`; a release whose end cannot be proven.
- `capacity-observation`: age of evidence, apart from the age of an observation.
- `capacity-namespace`: the second format.
- `run-plane`: evidence has a time.
- `agent-access`: the token of the server reads artifacts, and can no longer make a runner execute code.

## Scope

In: the program, the module's format 2, the document, the schedule, the pipeline out of reach, the proof with namespaces.

Out:

- Roles in a cloud and backends in a bucket: `add-object-storage-on-aws`. Here the backend is a Secret of the cluster, one per Capacity.
- What people write in `terraform/platform`: it stays as [ADR-0005](../../../docs/explanation/decisions/0005-terraform-gitlab-ci.md) says.
- Moving existing namespaces to states of their own.
- OpenTofu, Atlantis, a runner of our own ([ADR-0020](../../../docs/explanation/decisions/0020-terraform-per-capacity.md)).

## Dependencies

`record-executions`, `add-offerings-and-placements`.

## Impact

- New program `cmd/a2p-terraform`, new `terraform/modules/kubernetes/namespace/1/`, the protected branch `pipelines` in GitLab, with the pipeline alone, the image of the jobs, the RBAC of the two runners.
- `internal/gitlab`: one more read, a file of a job's artifact. The server's token gets the permission to read artifacts. `TestOnlyWrites` stays.
