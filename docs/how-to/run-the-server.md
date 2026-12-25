---
title: Run the server
description: Make the credentials and the configuration of a2p serve, start it against the kind cluster, rotate or revoke its tokens, and bring accepted requests back to GitHub.
audience: contributors
---

# Run the server

`a2p serve` runs on this machine and talks to the GitLab and the Kubernetes API of the
[kind cluster](run-platform.md). It writes merge requests only; you decide what is merged
([why](../explanation/decisions/0007-git-only-writes.md)).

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
| `kubernetes-token` | A token of the service account `a2p/server`, for 30 days | Replaces it |
| `kubernetes-ca.crt` | The cluster's certificate authority | Writes it again |
| `tls.crt`, `tls.key` | A self-signed certificate for `127.0.0.1` and `localhost`, for a year | Leaves them |
| `config.json` | The configuration | Leaves it |
| `alice.token` | The bearer token of `alice`, an example agent it records when there is none | Leaves it |

To use another directory, set `A2P_SERVE_DIR` for both `setup` and `mise run serve`. The
server's account has one GitLab token at a time: a `setup` in a second directory, for the same
project, revokes the token of the first.

It also adds the account to GitLab's setting `search_rate_limit_allowlist_raw`, and leaves the
others there. The server searches the merge requests for each call it answers, and GitLab
otherwise allows an account 30 searches a minute, for all your agents together. With a GitLab
whose settings you cannot change, expect `upstream_unavailable` above that, and `429` in the
server's log.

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

## Rotate the tokens

Before the 30 days are over, and with the server running if you like:

```bash
scripts/a2p.sh setup
```

The server reads its tokens at each call: no restart. For an agent's token, see
[Replace a token](manage-agents.md#replace-a-token). For the certificate, delete `tls.crt` and `tls.key`, run
`setup`, restart the server, and give the new `tls.crt` to its clients.

If the cluster was recreated, `setup` says which addresses in `config.json` are no longer
right: correct them. If the project `root/a2p` is not the one in the file, it stops without
replacing a token.

## Accept a request

A request is a merge request in the cluster's GitLab. Read it and its plan, and merge it in
[GitLab](run-platform.md#use-gitlab); closing it refuses it. Nothing else is needed: the
[pipeline](provide-resources-with-terraform.md#add-capacity) of `main` applies a `namespace`, and Argo CD, which reads GitLab's `main`, a
`gitlab-group` or a `cache` within a minute or two.

Accepted requests stay in GitLab. They do not go to GitHub, and `scripts/gitlab.sh push` keeps them when it brings GitHub's `main`.
[Save them](run-platform.md#save-and-restore-gitlabs-main) before you delete the cluster: `scripts/platform.sh down` does.

## Repair a Capacity that failed

The agent sees `failed` or `degraded`, and in the conditions the tool's own message when it is
about that Capacity. For a `namespace` it only names the pipeline: `scripts/gitlab.sh pipeline`
shows what Terraform said. For the others, a message that is not about that Capacity is in the
server's log.

- **The request is wrong**: correct its file on GitLab's `main`, or have the agent ask for a
  change.
- **Something else was wrong** in a `namespace`: run the job `apply` of `main` again in GitLab.
- **Something else was wrong** in a `gitlab-group` or a `cache`, for example a name that GitLab
  already has or a pod that cannot start: once it is right, Crossplane and Kubernetes go on by
  themselves.
- **Argo CD could not apply** a `gitlab-group` or a `cache`: it tries again for about 20 minutes,
  and for about 5 for what a cache installs. After that it waits for a new commit. To make it try
  the same commit again:

  ```bash
  app=a2p-groups        # or a2p-caches, or a2p-cache-NAME for what a cache installs
  kubectl --context kind-a2p -n argocd patch application "$app" --type merge \
    --patch '{"operation":{"sync":{"prune":true}}}'
  ```

## If a token of the server is stolen

**The GitLab token** cannot merge, approve, comment, change or close a merge request, delete a
branch, commit to `main`, use git over HTTP, or see another project. It can:

- read the repository, the merge requests, the pipelines and the logs of their jobs;
- commit to any branch that is not protected, also one you are reviewing, and open merge
  requests;
- by changing `.gitlab-ci.yml` on such a branch and opening a merge request, run a job on the
  plan runner. That job can read the cluster, except its Secrets, and Terraform's state. It can
  write to neither ([why this is accepted](../explanation/decisions/0005-terraform-gitlab-ci.md)).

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

**The database's password**, in `server.url`, can read every record: who the agents are, their policies and what they did, and digests of
tokens, not tokens. It cannot change an agent, a policy or an event. It can add events, but PostgreSQL writes in `recorded_by` who
added each one, and refuses the acts of an administrator from anybody else. It can also fill PostgreSQL's memory, so that nobody
gets through: the last line below ends that. Give the role a new password, and end the sessions that use the former:

```bash
rm ~/.config/a2p/database/server.url
scripts/database.sh setup
kubectl --context kind-a2p -n a2p-database delete pod a2p-database-0
```

**An agent's token** can request, change and release what that agent may, but nothing is
applied until you merge. [Replace it](manage-agents.md#replace-a-token), without an overlap.
