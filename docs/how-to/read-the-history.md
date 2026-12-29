---
title: Read the history of a Capacity
description: Find out who asked for a resource, who allowed and accepted it, what became of it, and what an administrator changed; release the Capacity of an agent that is gone.
audience: users
---

# Read the history of a Capacity

Everything here is read from the [database](run-the-database.md): it works while GitLab is away, and after its merge requests and branches are gone.
Agents read their own part [over HTTP](../reference/capacity-api.md#reading-the-history).

You need an administrator's connection:

```bash
export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
```

## Answer a question about one Capacity

```bash
dist/a2p capacity list                    # those that live; --all for the others too, --agent bob for one agent's
dist/a2p capacity show namespace.team-a
```

`show` prints each Capacity that ever had this id, with its requests and its events, the oldest first.

| Question | Where |
|---|---|
| Who created it? | The request `create`: `BY`. An agent is there by its id, or `import` and an administrator when the request was taken over from GitLab; `agent` at the top has its name of today, and `its owner` the people who answer for it |
| What was asked for, and which parameters changed? | `PARAMETERS` of each request |
| Which policy allowed it? | `POLICY` is a version of the agent's policy. `--json` has the policy itself |
| Which merge request, and who accepted it? | `MERGE REQUEST`, `DECIDED`, `BY`, `COMMIT` on `main` |
| Which engine makes it, and where? | `module` at the top, with the format of its file, and `placement` |
| What executed a request, and when? | The second table, [`EXECUTION`](../reference/cli.md#executions). `PAGE` is the pipeline of a `namespace`. For the other kinds, it was a synchronisation of Argo CD, which has no page |
| Did it fail before it succeeded? | The events `request.failed` and `request.succeeded`: each names its execution. When it failed several times, `request.failed` has the first |
| When was it provisioned and ready? | The events `capacity.phase_changed` |
| Was it ever degraded or drifted? | The same events |
| Was a bucket deleted by hand, and made again empty? | An event `capacity.observed` with `recreated`, in `--json`. Only for what Crossplane makes in a cloud |
| Who released it, and did that succeed? | The request `release`: `BY` and `STATUS`. `succeeded` means that the resources were seen to be gone |

## Find out why a merged request is not `ready`

A merge is only [one of five things](../explanation/control-plane.md#five-things-that-are-easily-confused). Look at them in this order:

| `show` says | It waits for |
|---|---|
| Request `submitted` | You: the merge request is open |
| Request `merged`, phase `provisioning` | Terraform's pipeline or Argo CD. The last event names what was missing. `EXECUTION` has what runs and since when, once something does |
| Request `failed` | [A repair](run-the-server.md#repair-a-capacity-that-failed). The last `capacity.observed` has the tool's message |
| Phase `degraded` | The resource itself: it was made and does not work |
| Phase `drifted` | A person or a program changed the cluster |
| Phase `unknown`, or `observed` is minutes ago | [The observer](run-the-server.md#when-an-agent-sees-an-old-state): the state is not known |

## See what was done, across Capacities

```bash
dist/a2p audit                                             # the latest 100 events, the newest last
dist/a2p audit --agent bob --since 2026-12-24T00:00:00Z     # also what administrators did to bob
dist/a2p audit --type policy.changed --limit 1000 --json
```

An event says when, who (`agent`, `administrator`, `server`, or a GitLab user), about which agent, Capacity and request, and which system it was
read from. Nobody can change or remove one with the server's or an administrator's everyday rights. It has no token and no key.

## Release the Capacity of an agent that is gone

```bash
dist/a2p capacity release namespace.team-a
```

This records a request in your name. A running server makes the merge request, and nothing happens before that is merged. It is refused while
another request for the Capacity is open: close that one in GitLab first. It is also refused while attachments or accesses name the
Capacity: the command names them, release those first.

## Keep a record of who read it

Reading is not an event. PostgreSQL can log the statements of an administrator, in the log of its pod:

```bash
kubectl --context kind-a2p -n a2p-database exec a2p-database-0 -- \
  psql -U postgres -c "ALTER ROLE operator SET log_statement = 'all'"
```

It counts from the next connection.
