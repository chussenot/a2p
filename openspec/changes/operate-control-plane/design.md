# Design

## Metrics

At `/metrics` on an address of its own, `metrics_listen`, which is not reachable by agents and off without that member.

| Metric | Labels | For |
|---|---|---|
| `a2p_requests_total` | operation, outcome | Use and refusals. `read`, or the action of a write; `ok`, or the code of the answer |
| `a2p_request_duration_seconds` | route, status | Speed |
| `a2p_capacities` | kind, module, placement, phase | What exists, and in which state |
| `a2p_oldest_seconds` | kind, module, placement, phase | How long the one that has been longest in this phase is in it |
| `a2p_deliveries_waiting`, `a2p_delivery_oldest_seconds` | | The outbox |
| `a2p_observation_age_seconds` | module | The oldest one |
| `a2p_evidence_age_seconds` | module, placement | The oldest one, of what is read from the documents of jobs |
| `a2p_evidence_max_age_seconds` | placement | What the placement allows, for the alert |
| `a2p_upstream_call_duration_seconds` | system, result | GitLab, Kubernetes, the database. A histogram counts too |
| `a2p_credential_expires_seconds` | credential | Days that are left |

No label has the name of an agent or of a Capacity: they are many, and they belong to people who may not read metrics. The numbers about Capacities come from the database when somebody reads the metrics: each server gives the same ones, so an alert takes the maximum. No other system is asked, since metrics are for the time when one is away; when it
is the database, its numbers are missing and the rest is there. The end of the Kubernetes token is in the token, that of the password in the database. A GitLab token with the rights of a2p cannot read its own (tried: 403, it would need to read all tokens of its user), so whoever
makes it writes the day into a file. The library is that of Prometheus ([ADR-0024](../../../docs/explanation/decisions/0024-metrics.md)).

## Alerts

| Alert | When | Page says |
|---|---|---|
| Delivery stands still | The oldest delivery waits 10 minutes | GitLab, token, project |
| Observation stands still | The oldest one is 5 minutes old | Servers, leases, database |
| Evidence is getting old | 80% of what the placement allows | The schedule of the refresh |
| Stuck | `provisioning` for 60 minutes, `releasing` for 24 hours | The engine of the label |
| A credential ends | 7 days are left; 10 minutes of the Kubernetes token, which the cluster renews when 12 are left | The renewal |
| A credential is refused | GitLab or Kubernetes refuses calls for 3 minutes, which is longer than a renewal takes | Who revoked it, the renewal |
| No numbers | No server gave those of the database for 5 minutes | Whether servers start, the migration, the database |

Rules are a file, `platform/alerts/a2p.yaml`, tested with `promtool`. One of two servers that does not start is not seen here, since the other gives the same numbers: what watches the Deployment sees it. The local cluster has no Prometheus: 16 GB are taken. A scenario reads `/metrics` and evaluates the rules with `promtool` on what it read.

## Two servers

A Deployment with two replicas on different nodes where there are several, a budget that keeps one, a rolling update in which a new server is ready before an old one ends. Sharing the work exists (`capacity-observation`), and so does a stop that finishes calls. `readyz` says today that GitLab and Kubernetes answer too. A balancer that asks it would take every server away when GitLab is down, though agents can still read and get receipts. So the Deployment asks a second path, `/servez`, which tests the database only; `readyz` stays what it is, for people and alerts (`serve-command`).

The migration of the database is a job before the update, with the login of the owner of the schema, not the server's.

## Credentials

| Credential | Renewed by | Every |
|---|---|---|
| Kubernetes token | The cluster: a projected token | an hour, by itself |
| GitLab token | A job of the platform, by GitLab's rotation of a token by itself | 20 of 30 days |
| Database password | The same job | 30 days |
| Tokens of agents | The administrator, as today | their choice; the metric says when |

GitLab revokes the former token in the moment in which it makes the new one. Two tokens side by side would need an identity that can make tokens for others, which could do more than a2p itself. So there is a gap, until the Secret has reached the servers' files: about a minute, at most two. In it GitLab refuses a2p. That is a case which exists: accepted requests wait, agents read what is recorded, and new requests get `upstream_refused` or
`upstream_unavailable` with a time to try again. The job checks that it can write the Secret before it rotates, and tries for as long as it lives; if it is lost in between, the alert fires and an administrator makes a token by the how-to. a2p reads the file at each use, as today. Task 3 tries first whether a fine-grained token can rotate itself; if not, the administrator's job makes the new one.

## Limit on Capacities

`"kinds": {"postgresql": {"max_capacities": 3}}`. Counted at the acceptance, in the transaction, over the living ones of this agent and kind: all that have not ended, requested ones too. One more: the outcome `limit_exceeded`, which exists in every version. A limit below what an agent has refuses new ones and ends none. Without it, no limit, as today.

## New versions of a chart or an image

What an engine runs for a Capacity is stated in its file: for Argo CD the revision of the chart, for Terraform the number of the root module. An offering and its placement say what a *new* one gets. A change by an agent keeps what the file says, so it can neither take a new version nor bring a former one back.

- `scripts/rollout.sh <placement> <kind> [--to <version>] [--first 1]` makes one branch that changes the version in files of a placement, and a merge request with the list. It runs as the operator. With `--settings` it does the same for the settings of an offering. a2p does not write it, and records at the next observation that `main` changed without a request, as `capacity-observation` says.
- The revision of a chart becomes a commit instead of `main`; nobody can make a tag in the project of requests. Admission lets only listed revisions pass (`add-offerings-and-placements`), so a rollout has three merge requests: the platform lists the new commit beside the former one; `rollout.sh` changes the files, which works in both directions as long as both are listed; the platform takes the former one off the list once no file names it, which the script tests.
- The image with Terraform and its providers is one per placement, named by the pipeline. A new one is tried first with `a2p-terraform refresh` over all files: a provider that sees a difference is found before it is used.
- Taking back is the same with the former version.

## Backup

A CronJob with `scripts/database.sh backup` to a volume outside the database's; in production, to what the platform has. The scenario `restore` loses the database, restores the last backup, runs the import, and compares with what was there.

## Security

`/metrics` has no secret and no name, and is still not for agents: it says how much there is. The rotation job can rotate one token, which is a2p's own, and write one Secret. A limit is a way to contain a stolen token of an agent.

## Migration and compatibility

Every new member of the configuration and the policy is optional. The scripts that start a2p on the machine stay for development. Format 1 keeps following `main`, and goes away with its Capacities.

## Tests

Unit: labels that must not exist, the limit with two servers at once. Scenario `operation`: a server is killed during 200 requests, GitLab is away for 10 minutes, a token is rotated under load, a rollout to one Capacity and back, a restore.

## Acceptance

1. With one of two servers killed under load, no request is lost and none is answered with an error for longer than 5 seconds.
2. Each alert fires in the scenario when its cause is made, and not otherwise.
3. The GitLab token is rotated during requests: no accepted one is lost, and new ones are refused for at most 2 minutes.
4. A restore of last night's backup and an import give the same Capacities, owners and policies as before.
5. A chart is changed: one Capacity gets it, then the rest, then all go back, and at the end all are `ready`. No Capacity was `failed`, `degraded` or `drifted` in between, and no pod of another one was replaced.
