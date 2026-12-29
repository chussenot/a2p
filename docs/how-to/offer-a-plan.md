---
title: Offer a plan
description: Offer agents a plan that a2p does not have itself, prepare another placement for it, open it to an agent, change it and take it away.
audience: contributors
---

# Offer a plan

a2p has [plans of its own](../reference/capacity-api.md#kinds), such as `small`, and makes them in the placement `local`. You offer others in the configuration of
the server: each has the settings that you give it, and the placements where it can be made. An agent can have one once its policy names it. It chooses the plan, and never
sees the place ([why](../explanation/decisions/0019-offerings-and-placements.md)).

This page offers `tiny`, a redis smaller than `small`, in `local` and in `local-b`. **`local-b` is an example** whose part of the platform is in this repository. It is in
the same cluster as `local`, with a directory of its own for its files, and an Argo CD project that limits what they install. A placement [in another cluster](add-a-cluster.md) needs more.

A `namespace` can be offered too. It has no plan, and Terraform makes it: see [Write a root module](write-a-root-module.md#offer-it).

## Before the first offering

**Replace every server first.** When you declare the first offering, no server older than schema version 10 may still run:
[migrate](run-the-database.md#migrate), replace all of them, and only then go on. An older one cannot read what is made with an offering. It answers a change or a release of it with
503, and one from before version 9 takes such a Capacity for released.

Then build the command, and say which administrator you are:

```bash
mise run build
export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
```

## Prepare a placement

`local` and `local-b` are ready: [go on](#declare-the-offering). For one of your own, its part of the platform comes first. The configuration of a2p does not make it,
and cannot get around it. In a checkout:

1. Make the Application that installs what is requested there. a2p looks for it by this name.

   ```bash
   placement=local-c
   mkdir "capacity/argocd/$placement"
   sed "s/a2p-placement-local/a2p-placement-$placement/; s/placement local,/placement $placement,/; s,capacity/argocd/local,capacity/argocd/$placement," \
     platform/apps/a2p-placement-local.yaml >"platform/apps/a2p-placement-$placement.yaml"
   ```

2. Say in `capacity/argocd/local-c/README.md` what the placement is for, as [the one of `local-b`](../../capacity/argocd/local-b/README.md) does. Without a file in it, Git does
   not keep the directory, and Argo CD finds none.
3. In [`platform/a2p/projects.yaml`](../../platform/a2p/projects.yaml), copy the `AppProject` `a2p-local-b`, and call it `a2p-local-c`.
4. In [`platform/a2p/applications.yaml`](../../platform/a2p/applications.yaml), add a line to the ConfigMap `a2p-applications`: the project, the repository, the revision, then the
   charts. The cluster refuses every Application that has no such line ([why](../explanation/control-plane.md#what-a-merged-file-can-do)).

   ```yaml
   parent.a2p-placement-local-c: a2p-local-c http://gitlab.gitlab.svc/root/a2p.git 3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b redis postgresql mysql rabbitmq kafka attachment
   ```

   The revision is a commit of `main`, so that a later change of a chart reaches nobody [without a rollout](roll-out-a-version.md).

5. Check it, then [commit and send it](run-platform.md#change-what-runs):

   ```bash
   scripts/platform_test.sh
   ```

Go on when `kubectl --context kind-a2p -n argocd get application a2p-placement-local-c` says `Synced`.

## Declare the offering

1. Add both lists to `~/.config/a2p/serve/config.json`. All members and limits: [Placements](../reference/cli.md#placements) and [Offerings](../reference/cli.md#offerings).

   ```json
   "placements": [
     {"name": "local-b", "provider": "kubernetes", "environment": "development",
      "argocd": {"project": "a2p-local-b", "repository": "http://gitlab.gitlab.svc/root/a2p.git",
                 "revision": "3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b"}},
     {"name": "local", "provider": "kubernetes", "environment": "development",
      "argocd": {"project": "default", "repository": "http://gitlab.gitlab.svc/root/a2p.git",
                 "revision": "3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b"}}
   ],
   "offerings": [
     {"kind": "redis", "plan": "tiny", "module": "argocd", "placements": ["local-b", "local"],
      "description": "64 MiB, 256 MiB of storage", "settings": {"memory_mib": 64, "storage_mib": 256}},
     {"kind": "attachment", "module": "argocd", "placements": ["local-b"]}
   ]
   ```

   - The project, the repository and the revision are those of a line of the ConfigMap `a2p-applications`.
   - The order of `placements` is that of preference: a new Capacity goes to the first one that the agent's policy lists.
   - Agents read the `description`: do not name a placement in it.
   - A placement with a service needs an `attachment` too. For `local`, a2p has it.

2. Give every server the same file, and restart one after the other. A server that finds a fault does not start, and names all of them:

   ```text
   a2p: offering redis.tiny: the module argocd has no setting cpu for a redis
   offering redis.tiny: the setting memory_mib must be a whole number from 32 to 131072
   ```

Until all have it, a server with the former file refuses the new plan as unknown, and leaves the Capacities of a placement that it lacks to the others.

Nobody can have the plan yet.

## Open it to an agent

Name the plan in the [policy](../reference/cli.md#policy) of the agent, and the placements beside `local`:

```json
{
  "max_open_changes": 5,
  "placements": ["local", "local-b"],
  "kinds": {
    "namespace": {},
    "redis": {"values": {"plan": ["small", "tiny"]}},
    "attachment": {}
  }
}
```

```bash
dist/a2p agent update alice --policy alice.json
```

```text
updated alice
placements: local, local-b
redis.tiny is not a plan of a2p itself: it opens something only where a configuration offers it
```

Read these lines. The command does not know the configuration, so a name with a typing error is accepted, and opens nothing.

- Without `placements`, the agent has `local`. It is then enough to name the plan.
- Keep `local` in the list unless you mean to close it: all that a2p offers itself is there, a `namespace` too.

This counts from the agent's next request. `GET /kinds` then lists `tiny`, with your description.

## See where it was made

The merge request of a `redis` called `orders` has one file, `capacity/argocd/local-b/redis/orders.json`, with the settings in it. Later:

```bash
dist/a2p capacity show redis.orders | grep -E '^(module|placement)'
```

```text
module     argocd, format 2
placement  local-b
```

A `failed` one whose message names the policy `a2p-application` was refused by the cluster: `project`, `repository` and `revision` of the placement are not together on a line of the
ConfigMap `a2p-applications`.

- **The line is wrong**: correct it, [send it](run-platform.md#change-what-runs), and make Argo CD [try again](run-the-server.md#repair-a-capacity-that-failed).
- **The configuration is wrong**: correct it, and restart every server. The file keeps what it was given, so have the agent release the Capacity and request it again.

## Change it

| To change | Do | What exists already |
|---|---|---|
| The settings or the description | Edit the offering, and restart every server | Keeps its settings, also when its agent changes it later, and so does a request that was accepted. [`scripts/rollout.sh`](roll-out-a-version.md#the-settings-of-an-offering) gives it the new ones |
| Where it can be made | The same, with `placements` of the offering | Stays where it is |
| The revision of the charts | [Roll it out](roll-out-a-version.md#a-chart) | Keeps the former one until a rollout |
| The project or the repository of the charts | First add a line for the new source to the ConfigMap, below, and send it. Then edit the placement, and restart every server | Keeps the former source |
| Who can have it | [The policy](manage-agents.md#change-what-an-agent-may-request) of the agent | Stays, and its agent can still change and release it |

An entry of the ConfigMap has one line for each source. Keep the former line while a Capacity has that source: without it Argo CD can install no change of that Capacity.

```yaml
parent.a2p-placement-local-b: |-
  a2p-local-b http://gitlab.gitlab.svc/root/a2p.git 3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b redis postgresql mysql rabbitmq kafka attachment
  a2p-local-b http://gitlab.example.com/platform/charts.git 0123456789abcdef0123456789abcdef01234567 redis postgresql mysql rabbitmq kafka attachment
```

The name of a placement stands for one provider, cluster, account and region for ever. Another place needs another name.

## Take it away

**The plan.** Remove its offering, and restart every server. A request for it is then refused as one for an unknown plan. What was made with it goes on, and can be changed and released.

**The placement**, once nothing is left in it:

1. Remove its services from the offerings, and restart every server. Leave the `attachment` as long as one of these services lives: without it nobody can attach to it any more.
2. See what lives there, and have the agents [release](use-a-service.md#release-it) it, the attachments first. Or [release it for them](read-the-history.md#release-the-capacity-of-an-agent-that-is-gone).

   ```bash
   dist/a2p capacity list --json | jq -r 'select(.placement == "local-b") | "\(.agent) \(.id)"'
   ```

3. When this prints nothing, remove the placement and the rest of its offerings, and restart every server. Before that, a server does not start without it:

   ```text
   a2p: living Capacities that are in the placement local-b, which the configuration does not have: 1
   ```

4. Remove its part of the platform, in one commit: `platform/apps/a2p-placement-NAME.yaml`, `capacity/argocd/NAME/`, its `AppProject` and its line in the ConfigMap.
   **Not before step 3**: with the Application, Argo CD begins to remove everything that is left in the placement, with its data, and stops there with
   `error getting app project` once the `AppProject` is gone. A commit that puts both back lets it go on: what it had begun to remove is lost.

A policy that still names the placement opens nothing there. To go back to a program from before offerings, release all that was made with one first ([how to find it](run-the-database.md#migrate)).
