# Proposal

## Why

What was proven until then was proven in one development account, one project and a cluster on one machine. Production differs in what can go wrong: accounts that must not see each other, people who have to be reached, costs that somebody pays, a cluster that can be lost. This change is the list of what has to be shown there, by whom, and with which evidence, before anyone
calls a2p ready for production.

## What Changes

- The environments are separate: a cluster, runners, state and accounts per trust domain, shown by attempts to cross them.
- Every Capacity can be charged to an owner, by labels that the cost tools of the company read.
- Recovery is rehearsed: a cluster, a state, a region's engine, a credential.
- The reference scenarios are run with teams that need them, and what they need differently becomes changes of its own.
- A record of readiness, with evidence for each line, that the owner signs or not.

## Capabilities

### New Capabilities

- `production-readiness`: what must have been shown, where, and how it is written down.

### Modified Capabilities

- `capacity-offerings`: a placement can be in another cluster.

## Scope

In: isolation, cost attribution, rehearsals, the reference scenarios with teams, the record.

Out:

- New kinds: each its own change, from a need that a team stated.
- A tenant model beyond accounts, projects and clusters.
- Availability of GitLab, of the clusters and of the clouds: their owners' statements are cited, not repeated.
- Certification of any kind.

## Dependencies

All former changes. From outside: accounts, projects and clusters that stand for production, the people who own them, teams with a need, and a decision of the owner. None of these can be made here.

## Impact

`docs/`, `terraform/bootstrap/`, `scripts/e2e.py`, `internal/kube` and the configuration for a second cluster. Other code only where a rehearsal finds a fault.
