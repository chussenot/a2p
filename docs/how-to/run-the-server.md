---
title: Run the server
description: Make the credentials and the configuration of a2p serve, start it against the kind cluster, rotate or revoke its tokens, accept requests, upgrade it, and repair a Capacity or an attachment that failed.
audience: contributors
---

# Run the server

`a2p serve` runs on this machine and talks to the GitLab and the Kubernetes API of the
[kind cluster](run-platform.md). It writes merge requests only; you decide what is merged
([why](../explanation/decisions/0007-git-only-writes.md)). For the servers that the cluster keeps, see [Run a2p in the cluster](run-a2p-in-the-cluster.md).

## Set it up

The platform must be [running](run-platform.md#start), with the Application `a2p` synced, and
the repository [sent to its GitLab](run-platform.md#send-this-repository-to-gitlab). Then:

```bash
scripts/a2p.sh setup
```

It sets up [the database](run-the-database.md), and makes a GitLab account for the server, `a2p-server-N` for the project number `N`, and
these files in `~/.config/a2p/serve/`, readable by you alone:

| File | Is | A second `setup` |
|---|---|---|
| `gitlab-token` | The token of that account, for 30 days | Replaces it, and revokes the one before |
| `gitlab-token-expires` | The day on which that token ends, for the [metrics](../reference/metrics.md) | Replaces it |
| `kubernetes-token` | A token of the service account `a2p/server`, for 30 days | Replaces it |
| `kubernetes-ca.crt` | The cluster's certificate authority | Writes it again |
| `tls.crt`, `tls.key` | A self-signed certificate for `127.0.0.1` and `localhost`, for a year | Leaves them |
| `config.json` | The configuration. Its one [offering](../reference/cli.md#offerings) gives each `namespace` a Terraform state of its own | Leaves it |
| `alice.token` | The bearer token of `alice`, an example agent it records when there is none | Leaves it |

To use another directory, set `A2P_SERVE_DIR` for both `setup` and `mise run serve`. The
server's account has one GitLab token at a time: a `setup` in a second directory, for the same
project, revokes the token of the first.

The profile of `alice`, `https://alice.example/ucp-profile.json`, is a placeholder: the server
fetches it, and refuses every request of `alice` until you
[give the address of a real one](manage-agents.md#change-what-an-agent-may-request) with `--profile`. For your own agents, see
[Manage agents](manage-agents.md).

## Start it and check it

```bash
mise run serve                # keeps running; Ctrl-C stops it
```

From another terminal:

```bash
curl --cacert ~/.config/a2p/serve/tls.crt https://127.0.0.1:8443/readyz
```

```json
{"database":"ok","gitlab":"ok","kubernetes":"ok"}
```

The status is 200 when the database, GitLab and Kubernetes all accept the server, else 503, and
the log says which call failed.

A client must trust `tls.crt`.

The numbers for your monitoring are at `http://127.0.0.1:9443/metrics`, [with alerts](answer-an-alert.md). A `config.json` from before has neither `metrics_listen` nor
`gitlab.token_expires_file`: [add them](../reference/cli.md#configuration-of-serve).

## Rotate the tokens

Before the 30 days are over, and with the server running if you like:

```bash
scripts/a2p.sh setup
```

The server reads its tokens at each call: no restart. The token of [another cluster](add-a-cluster.md#say-it-in-the-configuration) is not among them: make that one by hand. For an agent's token, see
[Replace a token](manage-agents.md#replace-a-token). For the certificate, delete `tls.crt` and `tls.key`, run
`setup`, restart the server, and give the new `tls.crt` to its clients.

If the cluster was recreated, `setup` says which addresses in `config.json` are no longer
right: correct them. If the project `root/a2p` is not the one in the file, it stops without
replacing a token: if GitLab was made again, [follow this](run-the-database.md#after-gitlab-was-made-again).

## Accept a request

A request is a merge request in the cluster's GitLab. Read it and its plan, and merge it in
[GitLab](run-platform.md#use-gitlab); closing it refuses it. Nothing else is needed: the
[pipeline](../reference/a2p-terraform.md#jobs) of `main` applies a `namespace`, and Argo CD, which reads GitLab's `main`, the
other kinds within a minute or two.

The server sees your decision within seconds, or at its next start when it was stopped.

Do not open a request again that you closed: what it names was checked when the agent asked, and is not checked again. It can release a service that an
attachment has come to name, or make an attachment without a service, or a second one with the same alias. [End](#end-an-attachment-that-cannot-be-removed) what is left of such an attachment.

Accepted requests stay in GitLab. They do not go to GitHub, and `scripts/gitlab.sh push` keeps them when it brings GitHub's `main`.
[Save them](run-platform.md#save-and-restore-gitlabs-main) before you delete the cluster: `scripts/platform.sh down` does.

## Run several servers

Start each with the same database and the same GitLab project. They share the work by the database: any of them answers any agent, and
finishes what another one left, within two minutes when it was killed. Nothing else is to be configured, but on one machine each needs a `listen` and a `metrics_listen` of its own.

They may have different versions while you replace them, and different [placements](../reference/cli.md#placements) while you restart them. A server leaves alone a Capacity whose
module, format or placement only another one has: it answers a change or a release of it with 503, and the other one does the work.
Before the first offering, [replace all of them](offer-a-plan.md#before-the-first-offering).

## When a request does not reach GitLab

An accepted request is recorded before GitLab is asked, and the server brings it there by itself, also when the agent never comes back or the
server was killed. It tries again after 5 seconds, then less and less often, up to once a minute. In the log, look for its `request` id:

| Log line | Means |
|---|---|
| `upstream`, with `request` | An attempt failed, and another follows. Nothing to do while GitLab is away |
| `write`, outcome `completed` | It has its merge request now |
| `a request was not submitted` | It was given up, and the agent can ask again. The `reason` is `main_changed` (its file was changed or removed meanwhile), `agent_inactive` (the agent was suspended or revoked before anything was sent), `gitlab_refused` (GitLab refused the merge request 5 times over 5 minutes) or `branch_altered` |
| `the branch of a request has a merge request that the server did not make` | Close that one: nobody but the server opens merge requests of `a2p/…` branches |
| `a merge request was opened again, and another request or agent has its place` | Close it. Merged, it would change another agent's Capacity |
| `a file on main is of another agent or another Capacity than its Capacity` | Its `owner` or its `uid` on `main` is not that of the database, so nobody can see, change or release it. Correct `main` |
| `GitLab has a merge request of the server that the registry does not know` | The database is older than GitLab: [take over what it lacks](run-the-database.md#after-a-restore) |

`branch_altered` means that somebody pushed to the server's branch before it had a merge request. Find out who, before you accept anything else.

## Upgrade a server that has Capacities

For a server from before a2p recorded requests. Its Capacities are on GitLab's `main`, and the database does not know them yet:

1. Stop every server, and [save the database](run-the-database.md#back-up-and-restore) if there is one.
2. Set the database up, or migrate it, and [import the agents](manage-agents.md#take-over-the-agents-of-a-former-configuration) if they are still
   in the configuration. Do not rename an agent before the next step: what is in GitLab names it by its former name only.
3. Look at what the database lacks, then record it:

   ```bash
   mise run build
   export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
   dist/a2p registry import --config ~/.config/a2p/serve/config.json
   dist/a2p registry import --config ~/.config/a2p/serve/config.json --apply
   ```

4. Start the server. Owners, open requests and keys are as before.

[What the import takes](run-the-database.md#after-a-restore), and what it leaves.

## Give each namespace a state of its own

For an installation from before the program [`a2p-terraform`](../reference/a2p-terraform.md), whose namespaces share one Terraform state:

1. In a checkout of the new commit, which must be on GitHub's `main`, send it to GitLab. This makes the branch `pipelines`, the runners of
   `root/a2p`, the image and the daily schedule:

   ```bash
   git fetch origin
   scripts/gitlab.sh push
   ```

2. Right after it, replace the server's token:

   ```bash
   scripts/a2p.sh setup
   ```

   The former token lacks the permission `read_job_artifact`: GitLab answers 403 when the server asks what a job did, so the log has `observation` for each
   namespace with a state of its own, and after 3 minutes its phase is `unknown`, `observation_stale`.

3. Replace [every server](offer-a-plan.md#before-the-first-offering). An older one leaves these namespaces to the others.
4. Add the offering to `~/.config/a2p/serve/config.json`, which `setup` leaves as it is, and restart every server:

   ```json
   "offerings": [
     {"kind": "namespace", "module": "terraform", "placements": ["local"], "settings": {"root_module": 1}}
   ]
   ```

From then on a new namespace has its file in `capacity/terraform/local/namespace/`. Those that exist stay in the shared state, and are changed and released there. To move
one, its agent releases it and requests it again: what is in it is lost.

To go back, remove the offering and restart every server: new namespaces are made in the former way, and the others go on. An older program needs all
that was made with the offering [released first](run-the-database.md#migrate).

## When an agent sees an old state

The server looks at every Capacity by itself, at least once a minute. When `observed_at` stays behind, or the phase is `unknown` with the reason
`observation_stale`, look in the log:

| Log line | Means |
|---|---|
| `observation`, with the Capacity | GitLab did not answer (or refused the server's token: a 403 can mean that it [lacks a permission](#give-each-namespace-a-state-of-its-own)). The last state stays, and the server looks again within a minute |
| `observer` | The database did not answer |
| `nothing can be concluded from the document of a job` | A job published something about this namespace that contradicts `main`, or that this version of a2p cannot read. The phase is `unknown` until [another job](repair-a-terraform-capacity.md#apply-again) says better |

One server looks at 4 Capacities of each cluster at a time, and keeps up with several hundred there. If `observed_at` lags for all of them, start another server.

## Repair a Capacity that failed

The agent sees `failed` or `degraded`, and in the conditions the tool's own message when it is
about that Capacity. Another message is in the server's log. The commands from here on are for the cluster of a2p: for a Capacity in
[another one](add-a-cluster.md), put the context of that one in the place of `kind-a2p`.

- **The request is wrong**: correct its file on GitLab's `main`, or have the agent ask for a
  change.
- **Something else was wrong** in a `namespace`: [repair what Terraform makes](repair-a-terraform-capacity.md).
- **Something else was wrong** in any other kind, for example a name that GitLab
  already has or a pod that cannot start: once it is right, Crossplane and Kubernetes go on by
  themselves. An `attachment` does not: [repair it](#repair-a-degraded-attachment).
- **Argo CD could not apply** a `gitlab-group`, a `cache` or a [service](../reference/capacity-api.md#services): it tries again for about
  20 minutes, and for about 5 for what a cache or a service installs. After that it waits for a new commit. To make it try
  the same commit again:

  ```bash
  app=a2p-groups        # or a2p-caches or a2p-KIND, a2p-placement-NAME for one made from an offering,
                        # or a2p-cache-NAME or an Application below for what one installs
  kubectl --context kind-a2p -n argocd patch application "$app" --type merge \
    --patch '{"operation":{"sync":{"prune":true}}}'
  ```

A service whose pod does not start stays `reconciling`, without end: look at the pod, for example
`kubectl -n a2p-redis-NAME describe pod redis-0`. Its pod is always `KIND-0`:

| Kind | Its Application and its namespace |
|---|---|
| `redis` | `a2p-redis-NAME` |
| `postgresql` | `a2p-pg-NAME` |
| `mysql` | `a2p-mysql-NAME` |
| `rabbitmq` | `a2p-rmq-NAME` |
| `kafka` | `a2p-kafka-NAME` |

## Repair a degraded attachment

An [attachment](../reference/capacity-api.md#attachment) is `degraded` when its credential was not delivered. First define, for
the attachment `orders-team-a` of the redis `orders` to the namespace `team-a`, with the alias `orders`:

```bash
k() { kubectl --context kind-a2p "$@"; }
name=orders-team-a alias=orders namespace=a2p-ns-team-a
kind=redis service=a2p-redis-orders        # the kind of the service, and its namespace, as in the table above
```

The condition `Available` says which case it is:

| Message | Do |
|---|---|
| `Argo CD repaired this attachment without delivering its credential: request another rotation` | Make Argo CD deliver again, below, or have the agent ask for a greater `rotation` |
| It has `this namespace does not belong to the owner of the attachment`, or says that a namespace is not found | The service or the namespace is another agent's, is gone, or came too late. If it is there now and of the same agent, deliver again. Otherwise have the agent release the attachment, and [end it](#end-an-attachment-that-cannot-be-removed): a rotation does not help |
| Any other `Argo CD: …` | A job failed. `k -n "$service" get jobs`, then `k -n "$service" logs job/JOB`: its log names the step and never a password. Once the service answers, deliver again |

To deliver again, make Argo CD synchronize everything, which runs the job:

```bash
k -n argocd patch application "a2p-att-$name" --type merge --patch '{"operation":{"sync":{"prune":true}}}'
```

The job leaves a password that works as it is, and otherwise makes another one: the pods that read the former must start again.
Do the same when an attachment is `ready` and its credential is refused, because somebody changed the Secret or dropped the user.

## End an attachment that cannot be removed

A released attachment is gone only when a job has dropped its user in the service. While that fails, it stays `releasing`, and its service and its
namespace are `in_use`. Other attachments are not held up. Define `k` and the five names [as above](#repair-a-degraded-attachment), and look:

```bash
k -n argocd get application "a2p-att-$name" -o jsonpath='{.metadata.deletionTimestamp}{"\n"}{.status.conditions}{"\n"}'
k get namespace "$service" -o jsonpath='{.metadata.annotations}{"\n"}'      # whose it is
k -n "$service" get pod "$kind-0"
k -n "$service" logs "job/a2p-att-0end-$name"
```

- **No time of deletion**: its release is not merged, or Argo CD has not read it yet. Nothing below applies.
- **No `DeletionError`**: Argo CD first ends the attempts of the last delivery, for 16 minutes at most. Wait.
- **`DeletionError`, and the service can work again**: repair the service. Argo CD tries again every half minute, and the attachment ends by itself.
- **`DeletionError`, and the service is gone for good or is another agent's**: end it by hand, in this order. `released` then says
  only what you did.

1. Remove the credential and the right to write it:

   ```bash
   k -n "$namespace" delete secret,role,rolebinding "a2p-att-$alias" --ignore-not-found
   ```

2. If the service still answers and is not another agent's, drop the user, from a checkout of this repository, with the commands that the job
   runs. It prints nothing when the user is gone, also when there was none, and otherwise says what failed:

   ```bash
   k -n "$service" exec "$kind-0" -- sh -c "$(cat "platform/attachment/files/$kind.sh")" "$kind.sh" drop "att_$name"
   ```

   If it does not, the user stays on its volume: do this step when that service ever comes back.
3. Let the Application go, without its job:

   ```bash
   k -n argocd patch application "a2p-att-$name" --type merge --patch '{"metadata":{"finalizers":null}}'
   ```

4. See what is left of it, and delete that too. It is in the namespace of the service, if there still is one:

   ```bash
   k get secrets,serviceaccounts,roles,rolebindings,jobs -A -o json | jq -r --arg name "$name" '.items[]
     | select(.metadata.annotations["a2p.chussenot.github.io/attachment"] == $name) | "\(.kind) \(.metadata.namespace)/\(.metadata.name)"'
   ```

The attachment is `released` within a minute, and what it named can be released.

`scripts/platform.sh down` does step 3 by itself for the attachments that did not end within three minutes, and names them.

## If the volume of a service is full

A `postgresql`, a `mysql`, a `rabbitmq` or a `kafka` stops, and its phase stays `reconciling`. A `redis` can no longer save what it is given.
Define `k`, `kind` and `service` [as above](#repair-a-degraded-attachment), and look for `No space left on device`:

```bash
k -n "$service" logs "$kind-0" --tail 20         # with --previous when it started again
k -n "$service" exec "$kind-0" -- df -h        # when the pod runs
k -n "$service" get pvc "data-$kind-0"         # its size, and its storage class
k get storageclass                             # ALLOWVOLUMEEXPANSION
```

**The class allows the expansion**: enlarge the claim, which keeps the data.

```bash
k -n "$service" patch pvc "data-$kind-0" --type merge --patch '{"spec":{"resources":{"requests":{"storage":"4Gi"}}}}'
k -n "$service" delete pod "$kind-0"           # some storage drivers enlarge the file system only then
```

Argo CD does not undo it, because the claim is not in the chart. A volume never becomes smaller again. a2p goes on showing the plan, which
has not changed, and the memory is still that of the plan.

**It does not**, as in the kind cluster, where a volume has no size of its own and is full when the disk of the node is:
[free the disk](manage-resources.md#2-free-disk), then delete the pod. The data is still there.

**Nothing can be freed**: empty the service. **This destroys its data for good**, so ask its agent first. An agent that needs more storage from
now on releases it and requests another with a greater plan instead: a change cannot change the plan.

```bash
k -n "$service" delete pvc "data-$kind-0" --wait=false
k -n "$service" delete pod "$kind-0"           # the claim goes with it, and both are made again
```

The users of its attachments were on that volume. Once the pod is ready, make Argo CD
[deliver again](#repair-a-degraded-attachment) for each attachment: it gets another password, and the pods that read the former must start again.

## If a token of the server is stolen

**The GitLab token** cannot merge, approve, comment, change or close a merge request, delete a
branch, commit to `main`, use git over HTTP, or see another project. It can:

- read the repository, the merge requests, the pipelines, and the logs and artifacts of their jobs;
- commit to any branch that is not protected, also one you are reviewing, and open merge
  requests. The jobs that this starts run no code from the branch, and a `.gitlab-ci.yml` there has no effect: the jobs are
  those of the protected branch `pipelines`, which the token cannot change
  ([why](../explanation/decisions/0020-terraform-per-capacity.md)).

One way is left: when it commits to a branch, yours or its own, and you then start a pipeline of the merge request, for instance with GitLab's
button for a rebase, the plan of `terraform/platform/` runs what is there. That job can read the cluster, except its Secrets, and Terraform's states. It can write to neither.

Run `scripts/a2p.sh setup`, which revokes it. Then look, in GitLab, for commits and merge
requests of `a2p-server-N` you do not expect, before you merge anything.

**The Kubernetes token** can `get` by its name a namespace, a quota, a limit range, an
Application of Argo CD or a group of Crossplane, and nothing else. `setup` does not end the
previous one. To do so, remove its account:

```bash
kubectl -n a2p delete serviceaccount server
kubectl -n a2p get serviceaccount server      # until Argo CD has made it again
scripts/a2p.sh setup
```

The token of [another cluster](add-a-cluster.md) can do the same there. End it in the same way, with the context of that cluster, and make another one by hand.

**The database's password**, in `server.url`, can read every record: who the agents are, their policies and what they did, and digests of
tokens, not tokens. It cannot change an agent, a policy, an event, or who asked for what. It can say that a request was merged or refused when it was
not: GitLab knows better, and the import corrects it. It can add events, but PostgreSQL writes in `recorded_by` who
added each one, and refuses the acts of an administrator from anybody else. It can also fill PostgreSQL's memory, so that nobody
gets through: the last line below ends that. Give the role a new password, and end the sessions that use the former:

```bash
rm ~/.config/a2p/database/server.url
scripts/database.sh setup
kubectl --context kind-a2p -n a2p-database delete pod a2p-database-0
```

**An agent's token** can request, change and release what that agent may, but nothing is
applied until you merge. [Replace it](manage-agents.md#replace-a-token), without an overlap.

**A reader's token** shows the Capacities of every agent, with their owners, parameters and addresses, and no credential. It can write nothing.
[Replace it](manage-readers.md#replace-the-token), without an overlap.
