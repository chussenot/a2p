# Design

## What stands for production

| | Local cluster | Development account | What this change needs |
|---|---|---|---|
| GitLab | One pod | the same | The company's, with its editions, runners, issuer |
| Clusters | kind | kind | EKS or GKE, two trust domains |
| Accounts, projects | – | one each | At least two per cloud, under the company's organisation policies |
| Network | none | public APIs | Private paths, controlled egress |
| People | the author | the author | Who merges, who is called, who pays |

A line of the record counts only with evidence from the right column.

## Isolation

One trust domain has: its cluster with its Crossplane, its runners, its accounts or projects, its state buckets. a2p, its database, the project of requests and that of the pipelines are one for all. a2p holds no right in any domain. GitLab does: whoever controls it, or can write to the project of the pipelines, can make a job that every domain trusts. Whether the company accepts that for production is a line of the record. If not, a domain gets an installation of its own, which needs no change.

With a second cluster, a2p reads two. A placement then names the address of its cluster, the file of its authority and that of a token that can `get`; the module gets the client of the placement; the host names in connections are those that hold in it; and the services of two placements can only be attached within one cluster.

Each cloud organisation refuses principals from outside: a resource control policy on AWS, a restriction of the domains on GCP. This closes what least privilege leaves open (`add-object-storage-on-aws`).

Attempts, in both directions between two domains: a job takes the other's role; a runner takes the other's jobs; a provider configuration names the other's role; a runner that was taken over uses every token it can get; a workload with the same namespace and name uses the other's grant; a file for one domain is delivered by the other's Argo CD.

## Cost

Tags and labels exist since the first cloud (`cloud-placement`). Added: the names that the company's cost tools expect, as configuration of the placement, as fixed values for all that is made there. The mapping from an agent to a cost centre is made where the report is made, from the id of the owner, which is on every resource, and the list of agents that `a2p agent list` gives. a2p does not learn what a cost centre is: it changes with the organisation, and a label would have to be changed on every resource. Shown by a report of one month, or of the days there are, in which each a2p resource has an owner.

Estimates before a merge are not built: an infracost-like job in the pipeline can add them for Terraform without a2p.

## Rehearsals

| Loss | Expected | Measured |
|---|---|---|
| A cluster with Crossplane | Cloud resources go on; a new cluster takes them over from `main` | Time until all are `ready` |
| A state | The next apply takes over what exists; nothing is made twice | Time; the plan is empty |
| A runner during an apply | The job is run again: it releases the old lock and takes over what exists | Time, by someone who follows the page |
| Trust in GitLab's keys changed | Executions fail, workloads go on | Time until the new keys are trusted |
| A role of a placement is stolen | Trust is removed; sessions end | Minutes until the last session is refused |
| a2p's database | Restore and import | Time; what is missing |

Each one is done by a person who did not write the page.

## Reference scenarios

Scenarios A to F of the study are the start. With each team: which kind, which plan, which numbers, which network. What does not fit is written as a need, and becomes an OpenSpec change or a documented no. This cannot be derived from this repository.

## The record

`docs/reference/production-readiness.md`: line, requirement, evidence, date, commit, who. A line without evidence says *not shown*. The status of the project in the README follows from it.

## Security, migration, compatibility

A review of the threat model with the company's security team is one line of the record. Nothing is migrated: production starts empty. The versions of the API stay.

## Acceptance

Every line of the record has evidence or the owner's written acceptance of its lack.
