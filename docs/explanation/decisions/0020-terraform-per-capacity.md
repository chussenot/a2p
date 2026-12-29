---
title: "ADR-0020: Terraform keeps one state per Capacity, runs no code of a request, and publishes evidence"
description: How GitLab CI executes Terraform for many agents in several accounts, why the pipeline and the modules leave the repository of requests, and how a2p learns what happened without reading a log or a state.
audience: contributors
---

# ADR-0020: Terraform keeps one state per Capacity, runs no code of a request, and publishes evidence

Status: Accepted. Changes [ADR-0005](0005-terraform-gitlab-ci.md) for what agents request; what is written by hand in `terraform/platform` stays under it.

## Context

One root module applies all requested namespaces from one state. One malformed file fails everyone's apply, and one slow database would hold every other request. A plan job runs on any branch, and Terraform can run code during a
plan: harmless while it can only read this cluster, not once it has a role in a cloud. And the server learns the result of an apply from a job's status, then looks at Kubernetes: a cloud resource is not there.

## Decision

- **GitLab CI stays the executor.** Reviewed plan, protected branch, two runners with two identities, logs, retries.
- **One state per Capacity.** Its key is the `uid` of the Capacity, so that a name which had another owner leads to no state of theirs; it is in the backend of the placement: a bucket of that account or project, or, for `local`, a Secret of the cluster.
- **A request is data**, once it has a state of its own. The repository that a2p writes to holds JSON. Root modules, providers and the program that runs Terraform are in an image whose tag is a hash of its sources, and the jobs are defined in a file that a2p's token cannot
  write: the protected branch `pipelines`, which GitLab's setting for the pipeline's file names. Pipeline variables cannot be overridden. The code in `terraform/platform` is an exception as long as it exists: written by the platform, for this cluster, and planned for no branch of a2p.
- **A merge is one step of `main`**: GitLab makes a merge commit, and the program follows first parents. What a branch removed and put back on its way releases nothing.
- **A job works on the Capacities that a push changed**, each on its own: init, apply, plan again, write its evidence. One that fails fails the job at its end, not the others.
- **An apply reads the newest `main`**, not the commit of its pipeline. Then an old pipeline that runs late does nothing wrong, and a retry is always right. It applies a saved plan, after a second look at `main`; Terraform refuses the plan if another job changed the state meanwhile, and the job begins again.
- **What holds data is made once**, and never replaced or made again while its file is there.
- **The provider is asked, not only the state.** What a killed job or a lost state left is taken over when it has the `uid` of the Capacity, and an end counts only when the provider has nothing left. So nothing of this needs a person who gives a job a name.
- **Only a commit that removed the file destroys**, not a file that is absent. A daily job, `finish`, tries again what a provider refused, such as a bucket that was not empty.
- **Evidence is a document** with a schema of a2p, an artifact of the job: the Capacity, the revision that was read, begin and end, the outcome, each resource with *matching*, *different* or
  *absent*, whether the provider says that it works, and the time. A scheduled pipeline refreshes it for every Capacity, without changing anything.
- **a2p reads that document through GitLab's API**, only from pipelines of `main`. The state and a plan file never leave the job.
- **Roles by federation.** The job's identity token is exchanged for a role of the placement. The role for applying trusts protected `main` only. The one for planning reads, and may read no secret. Each job asks for a token with an audience of its placement and command, and a role trusts one audience, so that a job gets no other placement's. The trust names the project whose job runs, because GitLab's `project_id` is that of the branch.
- **Root modules have versions**, all in the image, and a file names the one it was made with. A new image changes no Capacity.
- **Terraform 1.17, not OpenTofu**, for now. Its licence allows this use. Encrypted states would be the reason to change; with write-only arguments and no secret in the state they are not needed yet.

## Alternatives not kept

- **One state per placement and kind.** Fewer states, but one agent's database would lock all databases, and a plan would list the resources of others.
- **The pipeline in a project of its own**, the first plan. GitLab lets the service account of a project be a member of no other one, and starts no pipeline for who cannot read its file.
- **Fast-forward merges**, as before. Each commit of a branch would have been on `main`: a branch with an empty diff could release a Capacity.
- **State in GitLab.** A backend for every placement at once: it would be the one place whose loss is everybody's.
- **Atlantis, or a runner of our own.** They run the same image. Neither gives more than GitLab's plan and approval, and each is another service with credentials. If GitLab cannot be used somewhere, one of them can write the same document.
- **Parsing the log, or `terraform show`.** A log is not an interface, and the state holds what a2p must not have.
- **A package or an object in the cluster for the evidence.** An artifact of a job of `main` has a provenance that GitLab guarantees. A place that a job writes to needs a rule for who may.

## Consequences

- A namespace that exists stays in the shared state until it is released. New ones have their own. Both formats are read.
- A thousand Capacities are a thousand states. A refresh plans each: at some seconds each, with several jobs, that sets the shortest useful schedule.
- Evidence can be as old as the schedule. A Capacity says when it was observed, and is `unknown` when that is too long ago.
- Whoever is a Maintainer of the project of requests, or controls GitLab, can apply anything in every placement that trusts it.
- A lock that an interrupted job left is released once no job can hold it any more, after an hour or two.
- `prevent_destroy` does not protect against a removed file. What protects data is a property of the resource itself, and each root module must set it.
