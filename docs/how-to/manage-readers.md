---
title: Manage readers
description: Give Backstage or another system a token that reads the Capacities of every agent and can write nothing, replace it, and withdraw it.
audience: contributors
---

# Manage readers

A reader sees the Capacities of every agent in the [catalog](../reference/catalog.md) and can request, change or release none. It is not an
[agent](manage-agents.md): it has no policy and no profile. Make one for each system that reads.

Build the command, and say which administrator you are:

```bash
mise run build
export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
```

If the command says that it needs a newer schema, [migrate the database](run-the-database.md#migrate) first.

## Give Backstage its token

1. Make the reader. The token is alone on standard output, so that it goes to the file and nowhere else. It is never shown again:

   ```bash
   (umask 077; dist/a2p reader create --name backstage --description "The developer portal" >backstage.token)
   ```

2. Try it. It answers with the Capacities of every agent, 500 at most ([the others](../reference/catalog.md#pages)):

   ```bash
   curl --silent --show-error --cacert ~/.config/a2p/serve/tls.crt --header "Authorization: Bearer $(cat backstage.token)" \
     'https://127.0.0.1:8443/catalog/v1/capacities?limit=500' | jq
   ```

3. Give whoever runs Backstage the address of the server, its certificate `tls.crt`, and the token, through a file or a secret store, not in a
   message. The token belongs in Backstage's backend, never in a page or in a configuration that is committed: whoever has it reads
   the names, the owners and the parameters of every Capacity. The rest is theirs: [Show Capacity in Backstage](show-capacity-in-backstage.md).

## Replace the token

```bash
(umask 077; dist/a2p reader rotate-token backstage --overlap 24h >backstage.new) && mv backstage.new backstage.token
```

The former token works for one day more, so that Backstage has time to change over; 168 hours at most. Without `--overlap` it ends now: do that
when it was stolen.

## Withdraw it

```bash
dist/a2p reader revoke backstage         # for ever, from the next call
```

A revoked reader keeps its name: another one needs another name.

## See who reads

```bash
dist/a2p reader list                     # revoked ones too
dist/a2p reader inspect backstage        # its tokens' ids, and what administrators did to it
dist/a2p audit --type reader.created     # or reader.credential_created, or reader.revoked
```

The database does not record when a token was used. The [log of the server](../reference/cli.md#logs) has a line for each call, with the name of the reader.
