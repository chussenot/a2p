---
title: Manage agents
description: Record an agent, limit what it may request, replace or withdraw its tokens, suspend or revoke it, and take over the agents of a former configuration.
audience: contributors
---

# Manage agents

The agents that may use a2p, their tokens and their policies are records in
[the database](run-the-database.md). You change them with `a2p agent`; an agent cannot
([why](../explanation/decisions/0011-agent-identity.md)). Each change counts from the agent's next request, on every
server and without a restart, and is recorded with your name.

Build the command, and say which administrator you are:

```bash
mise run build
export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
```

## Record an agent

An agent needs a UCP profile at an `https` address of its own, and a policy, a JSON file:

```json
{
  "max_open_changes": 5,
  "kinds": {
    "namespace": {"max": {"cpu_millicores": 1000}},
    "cache": {},
    "redis": {"values": {"plan": ["small"]}, "max_capacities": 3},
    "attachment": {}
  }
}
```

It may request the kinds you name and no other. `max` lowers the highest value of a number; without it the
[range of the kind](../reference/capacity-api.md) applies. `values` lists what it may use of a parameter with listed values, and `max_capacities` is how many it can have at
a time: whoever steals its token can ask for no more. Without the
kind `attachment`, an agent cannot use its services, and without `access` no `object-storage`. A plan or a placement that you [offer yourself](offer-a-plan.md#open-it-to-an-agent) has to be named. `max_open_changes` is how many merge requests may
wait for you at a time, 5 if you leave it out.

```bash
(umask 077; dist/a2p agent create --name bob --owner "Team Data" \
  --profile https://bob.example/ucp-profile.json --policy bob.json >bob.token)
```

The token is alone on standard output, so that it goes to the file and nowhere else. It is never shown again. Give it to
the agent through a file or a secret store, not in a message: whoever has it can request in its name. What the policy opens is on standard error.

A name belongs to one agent at a time, a revoked one included, until that agent is renamed. So does a profile.

## See who they are

```bash
dist/a2p agent list
dist/a2p agent inspect bob      # its tokens' ids, every version of its policy, and all that was changed
```

`--json` prints the same for a program.

## Change what an agent may request

```bash
dist/a2p agent update bob --policy bob.json
```

The file replaces the whole policy, and the former versions are kept. What the agent already has stays, and it can still
release it, also when you no longer allow the kind, the plan or the placement. `--name`, `--owner`, `--description` and `--profile` change the rest. A renamed agent keeps
its Capacities: they belong to its id, which never changes.

## Replace a token

```bash
(umask 077; dist/a2p agent rotate-token bob --overlap 24h >bob.new) && mv bob.new bob.token
```

The former tokens work for one day more, so that the agent has time to change over; 168 hours at most. Without
`--overlap` they end now: do that when a token was stolen. The first file is another one on purpose: if the command
fails, you still have the token that works.

`dist/a2p agent revoke-token bob CREDENTIAL` ends one token and keeps the others. `inspect` shows their ids and when each was
last used.

## Stop an agent

```bash
dist/a2p agent suspend bob        # until: dist/a2p agent reactivate bob, with the same tokens
dist/a2p agent revoke bob         # for ever
```

Neither removes what the agent obtained, and merge requests that are open stay open: close them in
[GitLab](run-platform.md#use-gitlab) if you do not want them. To give back what a revoked agent had, [release it for the agent](read-the-history.md#release-the-capacity-of-an-agent-that-is-gone).

## Take over the agents of a former configuration

Before the registry, agents were in the server's `config.json`. The server now refuses that file, and says so.

1. Set the database up, then record them. Their tokens keep working:

   ```bash
   scripts/database.sh setup
   dist/a2p agent import --config ~/.config/a2p/serve/config.json
   ```

2. In the file, remove `agents` and add
   `"database": {"url_file": "/home/YOU/.config/a2p/database/server.url"}`.
3. Restart the server.

The import records all of them or none, and running it again changes nothing. If they already have Capacities,
[take these over](run-the-server.md#upgrade-a-server-that-has-capacities) before you start the server.
