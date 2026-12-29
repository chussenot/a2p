---
title: Metrics
description: Each metric of a2p serve with its labels, and the alerts that use them.
audience: users
---

# Metrics

`a2p serve` gives them at `GET /metrics` on [`metrics_listen`](cli.md#configuration-of-serve), in the format of Prometheus, over plain HTTP and without a credential. Without that field there are none, and the address of agents answers 404.

They have no name and no id of an agent, a Capacity or a request, but they say how much there is: let only what collects them reach that address. The reasons are in [ADR-0024](../explanation/decisions/0024-metrics.md).

## What each server counts

Since its start. Add up the servers.

| Metric | Labels | Value |
|---|---|---|
| `a2p_requests_total` | `operation`, `outcome` | Operations that agents asked for. `read`, `create`, `change` or `release`; `ok`, or the [code](capacity-api.md#errors) of the answer |
| `a2p_request_duration_seconds` | `method`, `route`, `status` | Histogram of all HTTP requests, those of readers too. The route is the pattern, such as `/v1/capacities/{id}` |
| `a2p_upstream_call_duration_seconds` | `system`, `result` | Histogram of the calls to `gitlab`, `kubernetes`, [another cluster](../how-to/add-a-cluster.md) as `kubernetes/<name>`, and the `database`. `ok`, `not found`, `invalid request`, `conflict`, `refused` or `unavailable` |

And those of the Go runtime and the process: `go_*`, `process_*`.

## What the database says

Every server gives the same ones: take the maximum, not the sum. When the database does not answer they are missing, but for the last two.

| Metric | Labels | Value |
|---|---|---|
| `a2p_capacities` | `kind`, `module`, `placement`, `phase` | Capacities that have not ended |
| `a2p_oldest_seconds` | `kind`, `module`, `placement`, `phase` | How long the one that is longest in this [phase](capacity-api.md#phases) is in it. Another reason does not begin it again |
| `a2p_deliveries_waiting` | | Accepted requests that GitLab does not have yet |
| `a2p_delivery_oldest_seconds` | | How long the oldest of them waits, 0 without any |
| `a2p_observation_age_seconds` | `module` | Age of the oldest observation. Up to a minute is usual |
| `a2p_evidence_age_seconds` | `module`, `placement` | Age of the oldest evidence, where a2p reads only what a job wrote down |
| `a2p_evidence_max_age_seconds` | `placement` | The [`evidence_max_age`](cli.md#placements), from which on the phase is `unknown` |
| `a2p_credential_expires_seconds` | `credential` | How long a credential of the server is still valid: `gitlab`, by [`gitlab.token_expires_file`](cli.md#configuration-of-serve); `kubernetes` and `kubernetes/<name>`, by the token itself; `database`, by the password's `VALID UNTIL`. One without a known end is missing |

## Alerts

[`platform/alerts/a2p.yaml`](../../platform/alerts/a2p.yaml) is a file of rules for Prometheus. The local cluster has no Prometheus and does not use it. Each alert has a page, in its annotation `page`: [answer an alert](../how-to/answer-an-alert.md).

| Alert | Fires when | Severity |
|---|---|---|
| `A2pDeliveryStandsStill` | An accepted request has waited 10 minutes for its merge request | page |
| `A2pObservationStandsStill` | A Capacity was not looked at for more than 5 minutes | page |
| `A2pCannotSee` | A placement has had a Capacity that is `unknown`, or that nobody has looked at yet, for 10 minutes | ticket |
| `A2pEvidenceGetsOld` | Evidence has 95% of the age that its placement allows | ticket |
| `A2pCapacityIsStuck` | A Capacity is `provisioning` or `reconciling` for an hour, or `releasing` for a day | ticket |
| `A2pCredentialEnds` | A credential has 7 days left; the Kubernetes token, which the cluster renews every hour, 10 minutes. That of another cluster: 10 minutes, or 7 days when nobody renewed it for a day | ticket |
| `A2pCredentialIsRefused` | GitLab or a cluster has refused calls for more than 3 minutes | page |
| `A2pGivesNoNumbers` | No server has given the numbers of the database for 5 minutes | page |

They do not see one of several servers that is gone or does not start, since the others give the same numbers. What watches the Deployment does.
