# Proposal

## Why

The state of a Capacity is worked out only when its agent asks, from up to a dozen calls to GitLab, Kubernetes and Argo
CD. When nobody asks, nobody notices: a Capacity that was degraded for an hour at night leaves no trace, and "when did it
become ready?" has no answer. Many agents that wait multiply the calls. And while GitLab restarts, nothing can be said about any Capacity,
although its state was known seconds before.

## What Changes

- Servers observe each living Capacity in the background, share the work, and record what they saw.
- `GET /capacities/{id}` and `GET /capacities` answer from the last observation. `observed_at` says how old it is; after 3 minutes
  without a new one, the phase is `unknown`.
- A change of phase, of a condition or of a resource is an event, with its source.
- A merged request ends as `succeeded`, `failed` or `superseded`, with the pipeline that executed it.

## Capabilities

### New Capabilities

- `capacity-observation`: who observes, when, what is recorded, how old an answer may be.

### Modified Capabilities

- `capacity-lifecycle`, `capacity-api`: "in the same request" becomes "in the same observation".
- `audit-trail`: events of observations.

## Scope

In: the observer, its projection, freshness, conclusions.

Out: watching Kubernetes or receiving webhooks; repairing drift; metrics and alerts; showing the history.

## Dependencies

`add-request-registry`. It works with either source of Argo CD, before or after `serve-gitops-from-gitlab`.

## Impact

- Code: `internal/server` (`read.go` splits into observing and answering), `internal/store`.
- The answers keep their schema. A phase can be up to 60 seconds late, where it was live.
- Decision: [ADR-0013](../../../docs/explanation/decisions/0013-consistency-and-observation.md).
