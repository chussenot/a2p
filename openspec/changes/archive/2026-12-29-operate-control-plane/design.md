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
| Evidence is getting old | 95% of what the placement allows: the refresh is daily, and 26 hours are allowed unless the placement says otherwise | The schedule of the refresh |
| Stuck | `provisioning` or `reconciling` for 60 minutes, `releasing` for 24 hours | The engine of the label |
| A credential ends | 7 days are left; 10 minutes of the Kubernetes token, which the cluster renews when 12 are left | The renewal |
| A credential is refused | GitLab or Kubernetes refuses calls for more than 3 minutes. A renewal takes 2 | Who revoked it, the renewal |
| No numbers | No server gave those of the database for 5 minutes | Whether servers start, the migration, the database |

Rules are a file, `platform/alerts/a2p.yaml`, tested with `promtool`. One of two servers that does not start is not seen here, since the other gives the same numbers: what watches the Deployment sees it. The local cluster has no Prometheus: 16 GB are taken. The scenario `operation` starts one on the machine, from the archive that `promtool` comes in, and lets it read the servers in the cluster with these rules.

## Two servers

The Application `a2p-server` delivers `platform/a2p-server/`: a Deployment with two replicas on different nodes where there are several, a budget that keeps one, a rolling update in which a new server is ready before an old one ends. Sharing the work exists (`capacity-observation`), and so does a stop that finishes calls. A server that is told to stop
waits 5 seconds first, so that no balancer still sends it a call.

`readyz` says today that GitLab and Kubernetes answer too. A balancer that asks it would take every server away when GitLab is down, though agents can still read and get receipts. So the Deployment asks a second path, `/servez`, which tests the database only, and that it can be written: a failover can leave a server on a replica. `readyz` stays what it is, for people and alerts (`serve-command`).

- **Migration**: a job before each delivery (`PreSync`), with the login of an administrator of its own, `platform`, in the namespace of the database. The server's login cannot do it. A migration that fails leaves the former servers.
- **Image**: the program alone, without a shell. Its tag is a hash of what it is built from, which `scripts/gitlab.sh` writes into the manifest in the protected branch that has the pipeline already, since no registry gives a digest here. So a rollout, and the way back, are commits, and a request of an agent can name no image.
- **Configuration**: `platform/a2p-server/config.json`, in Git and reviewed. The name of the ConfigMap has a hash of it, so another one replaces the servers, and the way back is a commit. What only an installation knows, the number of the project in GitLab, the address of the node and the network of this machine, is written into it together with the names of the images.
- **Secrets** are made by `scripts/a2p.sh cluster`, which `scripts/platform.sh up` calls: `a2p-database` and `a2p-certificate` for the servers, `a2p-gitlab` (a token) for them and the renewal, `a2p-renewer` for the renewal. The logins of the migration and of the backup are in the namespace of the database.
- **Replicas can be set to 0** for a restore: Argo CD leaves the number as it finds it.

The scripts that run a2p on the machine stay for development, with a token of their own.

### The profiles of agents

A server that does not listen on loopback fetches profiles from public addresses only. In a company the profile of an agent is at an internal one, so no such agent could be served. `agent_profile_networks` lists the networks that are allowed besides, empty by default. The addresses come from the registry of agents, which only an administrator writes, and not from a request. Still the server does not reach
`169.254.0.0/16`, loopback and the like, whatever the list says: nobody has a profile there, and the credentials of a cloud are.

## Credentials

| Credential | Renewed by | Every |
|---|---|---|
| Kubernetes token | The cluster: a projected token | an hour, by itself |
| GitLab token | The job `a2p-renew` of the platform, once a day | when 10 of 30 days are left |
| The job's own GitLab token | The same job, after that of a2p | the same |
| Database password | Nobody: it has no end. `scripts/database.sh setup` gives another one after a leak, once its file is removed | |
| Tokens of agents | The administrator, as today | their choice; the metric says when |

**Who may renew.** GitLab lets a fine-grained token rotate itself only when the token has that right, and then a2p would have it: whoever steals the token could keep it for ever and lock a2p out. So the job has an account of its own, a Maintainer of the project, whose token has one permission: to rotate the tokens of the project's service accounts. It can read no file and merge nothing. A thief of it
can become a2p in GitLab, and is seen, since a2p is refused from then on.

**The gap.** GitLab revokes the former token in the moment in which it makes the new one. Two tokens side by side would need an identity that can make tokens, which could do more than a2p itself. So there is a gap, until the Secret has reached the servers' files: about a minute, at most two. In it GitLab refuses a2p. That is a case which exists: accepted requests wait, agents read what is recorded, and new
requests get `upstream_refused`, or `upstream_unavailable`, each with a `Retry-After`: an agent cannot tell a renewal from a token that somebody revoked, and trying again is right in both. a2p reads the file at each use, as today.

**What can go wrong.** Somebody makes another token while the job still tries to write its own: the job reads the Secret again before each attempt, and leaves a token that it does not know. The job checks that it can write the Secret before it rotates, and tries for as long as it lives. It never repeats a rotation whose answer it did not get: the token it knows is revoked by then. If the new one is lost, the alert fires, and `scripts/a2p.sh cluster` makes another.

The job is a program, `cmd/a2p-renew`, in the image of the server: its two calls of GitLab and two of Kubernetes are tested against fakes, no token is on a command line, and it needs no image with a shell. The server's own packages cannot write to either (`TestOnlyWrites`), and that stays.

A password of the database that ends would need a renewal with another gap, or two roles. What PostgreSQL is in production, and whether it knows an identity of the platform instead of a password, is decided in `prepare-production`. The metric is there for a password that ends.

## Limit on Capacities

`"kinds": {"postgresql": {"max_capacities": 3}}`. Counted at the acceptance, in the transaction, over the living ones of this agent and kind: all that have not ended, requested ones too. One more: the outcome `limit_exceeded`, which exists in every version. A limit below what an agent has refuses new ones and ends none. Without it, no limit, as today.

## New versions of a chart or an image

What an engine runs for a Capacity is stated in its file: for Argo CD the revision of the chart, for Terraform the number of the root module. An offering and its placement say what a *new* one gets. A change by an agent keeps what the file says, so it can neither take a new version nor bring a former one back.

- `scripts/rollout.sh <placement> <kind> [--to <version>] [--first 1]` makes one branch that changes the version in files of a placement, and a merge request with the list. It runs as the operator. With `--settings` it does the same for the settings of an offering. a2p does not write it, and records at the next observation that `main` changed without a request, as `capacity-observation` says.
- The revision of a chart becomes a commit instead of `main`; nobody can make a tag in the project of requests. The configuration accepts no other form, for `local` too, since it cannot tell a branch from a tag. The images of every chart that is listed are loaded, not only those of the newest. Admission lets only listed revisions pass (`add-offerings-and-placements`), so a rollout has three merge requests: the platform lists the new commit beside the former one; `rollout.sh` changes the files, which works in both directions as long as both are listed; the platform takes the former one off the list once no file names it, which the script tests.
- The image with Terraform and its providers is one per placement, named by the pipeline. A new one is tried first with `a2p-terraform refresh` over all files: a provider that sees a difference is found before it is used.
- Taking back is the same with the former version.

## Backup

The CronJob `a2p-backup`, daily, writes `pg_dump` to a volume of its own, reads the copy to its end, and keeps the last 14. Its login can read every table and write none. `scripts/database.sh fetch FILE` brings the latest one to the machine, or one that is named: a database that was made anew is copied too, and that copy is empty; in production, what the platform has. The scenario loses the database, restores the last backup, runs the import, and compares with what was there.

## Security

`/metrics` has no secret and no name, and is still not for agents: it says how much there is. It has a port of its own that no Service names, but a pod that knows the address of a server can read it where no network policy holds, as on the local cluster. The renewal can rotate the tokens of a2p and its own, and write two Secrets, by name. The backup has everything that the database has, but no token: only digests. The server's ServiceAccount can still read no Secret. A limit is a way to contain a stolen token of an agent.

## Migration and compatibility

Every new member of the configuration and the policy is optional. The scripts that start a2p on the machine stay for development. Format 1 keeps following `main`, and goes away with its Capacities.

## Tests

Unit: labels that must not exist, the limit with two servers at once. Scenario `operation`: a server is killed during 200 requests, GitLab is away for 10 minutes, a token is rotated under load, a rollout to one Capacity and back, a restore.

## Acceptance

1. With one of two servers killed under load, no request is lost, and for no longer than 5 seconds is an agent without an answer. A request that the dead server had in its hands is recorded: its key gets `outcome_unknown` until the other server has taken it over, which can take a minute.
2. Each alert fires in the scenario when its cause is made, and not otherwise. `A2pEvidenceGetsOld` cannot: here everything is read live, and only what is at a cloud provider has evidence that gets old. Its number is tested with the document of a job, and its rule with a series.
3. The GitLab token is rotated during requests: no accepted one is lost, and new ones are refused for at most 2 minutes.
4. A restore of last night's backup and an import give the same Capacities, owners and policies as before.
5. A chart is changed: one Capacity gets it, then the rest, then all go back, and at the end all are `ready`. No Capacity was `failed`, `degraded` or `drifted` in between, and no pod of another one was replaced.
