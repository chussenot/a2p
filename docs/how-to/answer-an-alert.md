---
title: Answer an alert
description: What each alert of a2p means, what to look at first, and how to end it.
audience: users
---

# Answer an alert

The rules are in [`platform/alerts/a2p.yaml`](../../platform/alerts/a2p.yaml), and [the metrics](../reference/metrics.md) say what they measure. Give the file to your Prometheus, and let it read `metrics_listen` of every server.

No alert means that a resource is gone: what a2p delivered goes on without it. First see whether its systems answer:

```bash
curl --cacert ~/.config/a2p/serve/tls.crt https://127.0.0.1:8443/readyz
curl -s http://127.0.0.1:9443/metrics | grep '^a2p_'
```

## A2pDeliveryStandsStill

An agent has a receipt, and nobody can review its request, since GitLab does not have it.

1. `/readyz` names GitLab: bring it back, or [replace the token](run-the-server.md#rotate-the-tokens). The server tries again within a minute, and nothing is lost.
2. GitLab is well: the log line `upstream` with the `request` says [what it refuses](run-the-server.md#when-a-request-does-not-reach-gitlab).
3. No such line: the server that has the module and the placement of this Capacity stopped, and the others have another configuration. Start it again, or [give them the placement](offer-a-plan.md).

## A2pObservationStandsStill

Phases are old, and after 3 minutes agents see `unknown` with the reason `observation_stale`.

1. One module only: its engine is what the servers cannot read. The log line `observation` [says why](run-the-server.md#when-an-agent-sees-an-old-state).
2. All of them: GitLab, which every observation reads, or the database, or no server has the time. Start another one if `observed_at` of all Capacities lags while calls are quick.
3. Those of one placement only: its cluster answers slowly. That holds up nothing in another cluster.

## A2pCannotSee

a2p looks, and cannot say what is there. The label names the placement, and `dist/a2p capacity list` the Capacities.

1. `/readyz` names a cluster: it does not answer, or [refuses the token](#a2pcredentialisrefused). What is in it probably goes on. [Until it is back](add-a-cluster.md#when-it-is-silent), nothing new can be asked for there.
2. The reason is `evidence_stale`: [the daily pipeline](#a2pevidencegetsold) did not run.
3. It was observed `never`: it came with [the import](recover.md), and [nobody has looked yet](#a2pobservationstandsstill), as while GitLab is away.
4. Another reason: [the history](read-the-history.md) has the message of the last observation.

## A2pEvidenceGetsOld

For what a2p cannot read itself, it believes the document of a job, for as long as the placement says. The daily pipeline that renews it did not run, or failed.

1. In GitLab, open the schedule `refresh and finish` of the project, and its last pipeline.
2. No pipeline: is the schedule active, and does its owner still have the right to run it? `scripts/platform.sh up` sets the one of the local platform again.
3. A failed job: [see what Terraform said](repair-a-terraform-capacity.md#see-what-terraform-said). Then run the schedule again.

Until then the phase becomes `unknown` with the reason `evidence_stale`. The resource is as it was.

## A2pCapacityIsStuck

The request was merged, and its engine is not at its end. In `reconciling` the resource was `ready` once and is being changed, or its engine does not say that it is well. The labels name the kind, the module and the placement.

```bash
dist/a2p capacity list             # which one: the phase, and since when it was observed
```

[Find out why](read-the-history.md#find-out-why-a-merged-request-is-not-ready), then by the module:

| `module` | Look at |
|---|---|
| `terraform`, `terraform-aws`, `terraform-gcp` | [Its pipeline](repair-a-terraform-capacity.md): a job that waits for a runner or a lock |
| `argocd` | [Its Application](run-the-server.md#repair-a-capacity-that-failed): a pod that is not scheduled, a volume that is not made |
| `crossplane` | The conditions of its managed resource, and [Crossplane's token](run-platform.md#renew-the-tokens) |
| `crossplane-aws` | [What AWS answered](make-with-crossplane-on-aws.md#when-something-is-wrong) |
| `crossplane-gcp` | [What Google answered](make-with-crossplane-on-gcp.md#when-something-is-wrong) |

A release that failed does not raise this alert, for example of [a bucket that is not empty](empty-a-bucket.md). Look for `release_failed` in `dist/a2p capacity list` from time to time.

A release that takes days usually waits for something in the namespace that somebody else made, or for a [service that an attachment still needs](run-the-server.md#end-an-attachment-that-cannot-be-removed).

## A2pCredentialEnds

Nothing renewed the credential, and a2p stops when it ends. The label says which one.

| `credential` | Renew it |
|---|---|
| `gitlab`, in the cluster | The job `a2p-renew` did not do it for days: [read its log and run it](run-a2p-in-the-cluster.md#renew-the-credentials). If its own token has ended, `scripts/a2p.sh cluster` makes both again |
| `kubernetes`, in the cluster | The node renews it every hour. Look at the events of the pod |
| `gitlab`, `kubernetes`, on a machine | [Rotate the tokens](run-the-server.md#rotate-the-tokens). A server reads the new ones at its next call |
| `kubernetes/<name>` | That of [another cluster](add-a-cluster.md#say-it-in-the-configuration): make a new one there, and write it into its file |
| `database` | Give the login of the server [another password](run-the-database.md#use-a-postgresql-that-runs-elsewhere) and write it into the file of `database.url_file` |

Whoever makes the GitLab token by hand writes its last day into the file of `gitlab.token_expires_file` too. Otherwise the alert goes on, or the next one never comes.

## A2pCredentialIsRefused

A renewal of the GitLab token can take two minutes, in which GitLab refuses the former one. This has lasted longer: the token was revoked, has ended, or lost a right.

1. The label `system` says who refuses. The log line of the call has the status: 401 for a token that is not valid, 403 for a right that it lacks.
2. If nobody changed anything, [a thief may have made you revoke it](run-the-server.md#if-a-token-of-the-server-is-stolen): find out first.
3. [Rotate the tokens](run-the-server.md#rotate-the-tokens). They get [the rights that the server needs](../reference/cli.md#the-token-for-gitlab). For `kubernetes/<name>`, make a token [in that cluster](add-a-cluster.md#say-it-in-the-configuration).

## A2pGivesNoNumbers

No server runs, none can be read, or none reaches its database.

1. A server that ended says why in its last line. `the schema has version`, after an update: [migrate](run-the-database.md#migrate), with the program of the new version.
2. Servers run, and `/readyz` names the database: [bring it back](run-the-database.md#when-something-is-wrong).
3. Both are well: Prometheus does not reach `metrics_listen`.
