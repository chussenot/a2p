# Proposal

## Why

a2p runs on one machine, started by a script, with tokens that end after 30 days, and says what it does in logs only. Nobody is told when Capacities wait, when an engine is silent, or when a token is about to end. An agent can own as many services as its owner merges. None of that depends on a cloud, and all of it is
needed before anyone relies on a2p.

## What Changes

- Metrics for Prometheus, and alerts with a page for each.
- a2p runs in the cluster as two servers, delivered by Argo CD, and loses one without an agent noticing.
- Its tokens for GitLab and Kubernetes are renewed by the platform, before they end, without a restart.
- A policy limits how many Capacities of a kind an agent can have.
- A change of a chart or an image reaches Capacities placement by placement, and can be taken back.
- A backup of the database is made on a schedule and a restore is rehearsed by a scenario.

## Capabilities

### New Capabilities

- `control-plane-operation`: what is measured, what is alerted, how it survives the loss of a part, how its credentials live.

### Modified Capabilities

- `agent-access`: a limit on the number of Capacities.
- `run-plane`: how a new version of what an engine runs reaches Capacities.
- `serve-command`: a check for a balancer.
- `ucp-discovery`: an operator can allow networks for the profiles of agents.

## Scope

In: the control plane and the local platform.

Out:

- High availability of GitLab, PostgreSQL, Argo CD and Crossplane: each belongs to who runs it in production. This change says what a2p does when they are away, and measures it.
- Traces. One request id goes through logs, commit and events. When a second service calls a2p, traces are worth it.
- Dashboards beyond one, a service level that somebody has to sign.
- Quotas in money.
- Anything in a cloud (`prepare-production`).

## Dependencies

`run-terraform-per-capacity`.

## Impact

`internal/server` (metrics, a second listener), `internal/capacity/policy.go`, `internal/store`, `platform/a2p/`, `scripts/a2p.sh`, one library for the format of metrics: `github.com/prometheus/client_golang`. A runtime dependency needs an ADR here: it comes with task 1.
