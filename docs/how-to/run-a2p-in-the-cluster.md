---
title: Run a2p in the cluster
description: Reach the two servers that Argo CD keeps in the cluster, change their configuration, serve agents of an internal network, renew their credentials, stop them for a restore, and find out why one does not start.
audience: maintainers
---

# Run a2p in the cluster

`scripts/platform.sh up` also starts a2p itself: two servers, so that losing one goes unnoticed. They use the database `a2p` and the project `root/a2p`, as
[a server on this machine](run-the-server.md) does, with a token of their own. Both can run at the same time.

| Made by | What |
|---|---|
| Git, in [`platform/a2p-server/`](../../platform/a2p-server/kustomization.yaml) | The servers, their configuration, the job that migrates the database before each new version, the job that renews the tokens |
| `scripts/gitlab.sh push` | The names of the images, the number of the project and the address of the node, which it writes into that and sends to the branch `pipelines`. Argo CD reads a2p from there: no request of an agent can change it |
| `scripts/a2p.sh cluster` | The Secrets: `a2p-database`, `a2p-gitlab`, `a2p-renewer`, `a2p-certificate`. One that works stays |

## Reach them

```bash
node="$(scripts/gitlab.sh url | sed 's,.*//\(.*\):.*,\1,')"
kubectl --context kind-a2p -n a2p get secret a2p-certificate -o 'jsonpath={.data.tls\.crt}' | base64 -d >a2p.crt
curl --noproxy '*' --cacert a2p.crt "https://$node:30443/readyz"
```

In a pod the address is `https://a2p-server.a2p.svc`. The metrics are at port 9090 of each pod, which no Service has:

```bash
kubectl --context kind-a2p get --raw "/api/v1/namespaces/a2p/pods/POD:9090/proxy/metrics"
```

## Change the configuration

Edit [`platform/a2p-server/config.json`](../../platform/a2p-server/config.json), merge it, and [send it to GitLab](run-platform.md#send-this-repository-to-gitlab). The
servers are replaced one after the other. To go back, revert the commit. The fields that say `0`, `""` or `a2p.invalid` are filled in by the push.

The files of [another cluster](add-a-cluster.md) are not in the pods by themselves: put its token and its authority into a Secret of the namespace `a2p`, and mount that in
[`platform/a2p-server/server.yaml`](../../platform/a2p-server/server.yaml), as the other Secrets are, in the same commit.

A configuration with which a server cannot start stops the change: the former servers go on, and the Application `a2p-server` is `Progressing`.

## Serve agents of an internal network

A server fetches the profile of an agent from public addresses only, unless `agent_profile_networks` names the network. On this cluster the push writes the one of
this machine into it. If the certificates of these profiles are not from a public authority, or that of GitLab is not, give the servers yours:

```bash
kubectl --context kind-a2p -n a2p create configmap a2p-authorities --from-file=company.crt
kubectl --context kind-a2p -n a2p rollout restart deployment a2p-server
```

## Renew the credentials

| Credential | Is renewed |
|---|---|
| Kubernetes | Every hour, by the cluster |
| [Another cluster](add-a-cluster.md) | Never by itself: write a new token into its Secret, and the servers have it about a minute later |
| GitLab: a2p's, and the one that renews it | By the job `a2p-renew`, daily, when 10 of their 30 days are left |
| Database | Never: it has no end. After a leak, [give it another password](run-the-server.md#if-a-token-of-the-server-is-stolen) |
| Certificate | By `scripts/a2p.sh cluster`, which every `up` runs, in its last 30 days |

GitLab ends the former token as it makes the new one, and the servers have the new one about a minute later. Meanwhile agents read what is recorded, requests that were
accepted wait, and new ones are refused with a time to try again.

To see what the job does, run it now:

```bash
kubectl --context kind-a2p -n a2p create job --from=cronjob/a2p-renew renew-now
kubectl --context kind-a2p -n a2p logs --follow job/renew-now
```

If a token has ended, was revoked or was lost, `scripts/a2p.sh cluster` makes another.

**After a leak of a2p's token**, make the Secret again. The former token is revoked:

```bash
kubectl --context kind-a2p -n a2p delete secret a2p-gitlab
scripts/a2p.sh cluster
```

**The token in `a2p-renewer`** can rotate the tokens of `a2p-server-N` and `a2p-renewer-N`, and nothing else. A thief of it can become a2p in GitLab. From then on GitLab refuses a2p,
and [an alert says so](answer-an-alert.md#a2pcredentialisrefused). Delete both Secrets, then run the same command.

## Stop them

A restore of the database needs that no server is connected. Argo CD leaves the number of servers as it is:

```bash
kubectl --context kind-a2p -n a2p scale deployment a2p-server --replicas=0
kubectl --context kind-a2p -n a2p wait --for=delete pod --selector app=a2p-server --timeout=90s
```

`--replicas=2` starts them again.

## When something is wrong

| You see | Do |
|---|---|
| A pod waits in `ContainerCreating` or `CreateContainerConfigError` | A Secret is missing: `scripts/a2p.sh cluster` |
| The Application `a2p-server` waits for the job `a2p-migrate` | `kubectl --context kind-a2p -n a2p-database logs job/a2p-migrate`. Until it succeeds the former servers go on |
| `ErrImagePull` | The image is not on the node, which cannot download: `scripts/gitlab.sh push` builds and loads it |
| `readyz` says `gitlab: unavailable` | [The credential is refused](answer-an-alert.md#a2pcredentialisrefused), or GitLab does not run |
| `too many connections for role "a2p_server"` | All servers on one PostgreSQL have 50 together, and each takes up to 10. In a rollout the former ones count too: two servers need up to 40, three up to 60. Before a third one, as an administrator of PostgreSQL: `ALTER ROLE a2p_server CONNECTION LIMIT 70`, and keep it under `max_connections` |
| A server is not ready, and its log says `not serving` | It cannot write to the database: `scripts/platform.sh status` |
