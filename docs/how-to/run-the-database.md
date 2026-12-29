---
title: Run the database
description: Set up the PostgreSQL in which a2p keeps its records, add an administrator, back it up, restore it, and use one that runs elsewhere.
audience: contributors
---

# Run the database

a2p keeps its records in a PostgreSQL of its own. It decides nothing about infrastructure: what
exists is what GitLab's `main` and the cluster say
([why](../explanation/decisions/0010-postgresql.md)). GitLab and Argo CD run without it.

## Set it up

[`scripts/platform.sh up`](run-platform.md#start) installs PostgreSQL in the cluster. Then:

```bash
scripts/database.sh setup
```

It makes the roles and the database `a2p`, applies the migrations, and writes in
`~/.config/a2p/database/`, readable by you alone:

| File | Connects as | For |
|---|---|---|
| `server.url` | `a2p_server`, which can neither delete a record nor change a table | `a2p serve` |
| `admin.url` | `operator`, an administrator | The `a2p` commands with `--database` |

Run it again at any time: after a [migration](#migrate) was added, or when the cluster was made
again and its address changed. Passwords and records stay. If the volume is gone
with the cluster, [restore](#back-up-and-restore) the records after it.

```bash
go run ./cmd/a2p database status --database ~/.config/a2p/database/admin.url
```

It prints the schema's version, what is missing, and the number of records of each table.

## Add an administrator, or replace a lost password

```bash
scripts/database.sh admin NAME      # writes ~/.config/a2p/database/admin-NAME.url
```

Give each person a name of their own: PostgreSQL checks it, and a2p records it with each change.
The same command gives an existing administrator a new password and keeps the name. Whoever
controls the cluster can run it.

## Back up and restore

```bash
scripts/database.sh backup FILE     # while servers work
scripts/database.sh restore FILE    # stop the servers first
```

Stop [those in the cluster](run-a2p-in-the-cluster.md#stop-them) too.

The cluster makes a copy by itself every night and keeps the last 14 (the job `a2p-backup`). It lies beside the database, on the same disk of this machine, so it helps after a lost
database, not after a lost cluster. This writes one to a file, for `restore` or for another place, and lists those that are there:

```bash
scripts/database.sh fetch FILE           # the latest one
scripts/database.sh fetch FILE COPY      # the one with this name
```

After a loss, take the last copy from before it by its name: a new database is copied every night too, and is empty.

No alert says that copies fail. Fetch one from time to time, and look at the date in its name. A volume that is full stays full until you remove a copy: the job removes the oldest only
after it made a new one.

`restore` fills a copy, migrates it, and only then puts it in the place of `a2p`. Until that moment
nothing changes, so a command that failed or was stopped can be run again. The former database
stays, under the name the command prints. Remove it when you no longer need it:

```bash
scripts/database.sh drop a2p_before_TIME
```

**A restore also brings back rights.** A token, an agent or a [reader](manage-readers.md) revoked after the backup works again, and a limit lowered since is
the former one. Before you start the server, compare `a2p agent list`,
[`a2p agent inspect`](manage-agents.md#see-who-they-are) and `a2p reader list` with what you changed, and do it again.

A restore does not touch GitLab or the cluster. Requests made after the backup are still there as
merge requests and files, but their records are not: [take them over](#after-a-restore).

`scripts/platform.sh down` first saves the database to `~/.local/state/a2p/a2p-database-TIME.dump`.
After the next `up`, run `setup`, then `restore` with that file. A copy has no
roles: run `scripts/database.sh admin NAME` again for each administrator but `operator`. It saves `a2p` only, not a former
database or one made with `create`. `scripts/kind.sh down` saves nothing.

A backup has no token, only digests. Records are never removed; an event takes about 1 KB.

## After a restore

GitLab has gone on since the backup. Before you start the server, which would otherwise accept the release of a service or a namespace whose
attachment is newer than the backup:

1. Withdraw again the rights that came back, as above.
2. Look at what the database lacks, then record it:

   ```bash
   mise run build
   export A2P_DATABASE_URL_FILE=~/.config/a2p/database/admin.url
   dist/a2p registry import --config ~/.config/a2p/serve/config.json
   dist/a2p registry import --config ~/.config/a2p/serve/config.json --apply
   ```

3. An agent recorded after the backup is there again, `suspended`: GitLab knows its id and its name, and nothing else. Give it the rest.
   It is called `recovered-…` if its name was taken meanwhile; `--name` changes that.

   ```bash
   dist/a2p agent update bob --owner "Team Data" --profile https://bob.example/ucp-profile.json --policy bob.json
   (umask 077; dist/a2p agent rotate-token bob >bob.token)
   dist/a2p agent reactivate bob
   ```

4. Start the server. A key used after the backup gives its receipt again.

When GitLab has no record any more of the creation of an attachment, nobody knows what it names: until its agent requests another `rotation` or its
release is executed, no service and no namespace of that agent can be released, and the refusal names the attachment. Nor can the agent make another attachment.

The import records everything it prints or nothing, and only reads GitLab. Run it again whenever you like: then it says `nothing to record`. What starts with
`not as in GitLab:` was left out, with the reason. It believes the merge requests of the server's own account whose commit has the same record, and the
commits of `main` that nobody else's merge request brought. A Capacity in a [placement](../reference/cli.md#placements) that
the configuration lacks is left out too: declare the placement, and run it again. The rest stays without an owner, and no agent can take its name. If
a record from before the registry names an agent that nobody is called, the import stops. When that agent has another name now, add `--agent NAME=ID` with its id, which
the later records in GitLab have; else `dist/a2p agent create` it, and run the import again. If two agents had that name, it stops too and names them: `--agent` again, with the id of the right one.

## After GitLab was made again

Its merge requests are gone, and the project has another number. Fill it from [its backup](run-platform.md#save-and-restore-gitlabs-main), then:

1. In `~/.config/a2p/serve/config.json`, set `gitlab.project_id` to the new number `N` and `gitlab.username` to `a2p-server-N`:

   ```bash
   scripts/gitlab.sh api projects/root%2Fa2p | jq .id
   ```

2. `scripts/a2p.sh setup` makes the new account and its token.
3. Run the import as [after a restore](#after-a-restore). Requests that were not merged yet end as `rejected`: the agents ask again.

If the database is lost too, and without a backup: `scripts/database.sh setup`, then the import. It finds the Capacities, their owners and the last
request of each on `main`; policies, tokens and the history are gone, and step 3 of a restore applies to every agent.

## Migrate

```bash
scripts/database.sh backup before.dump
go run ./cmd/a2p database migrate --database ~/.config/a2p/database/admin.url
```

Migrate before you start a newer server: it refuses an older schema. The server that runs meanwhile
works on the schema of the next release.

**To go back**, stop the newer servers and start the former program. The schema stays as it is, and you need no restore: a migration only adds,
and the former program ignores what it does not know in the database. In the configuration it refuses a member that it does not know: start it with
the file that it had. It cannot work on a Capacity whose module or format it does not have, and does not start
while one lives:

```text
a2p: living Capacities that need the module argocd and its format 2, which this program does not have: 1
```

Then start the newer program again, and have these Capacities released first. A program that needs a schema older than version 9 knows format 1
only and does not check: before you start one, make sure that this prints nothing.

```bash
go run ./cmd/a2p capacity list --json --database ~/.config/a2p/database/admin.url | jq -c 'select(.format > 1) | {id, module, format}'
```

Everything that was made with an [offering](offer-a-plan.md) has format 2. Remove `offerings` and `placements` from the configuration too: a program that needs a
schema older than version 10 does not start with them. It also ignores `placements` in a policy, so an agent that you had closed `local` to can request there again.

A program that needs a schema older than version 11 does not start with [`clusters`](add-a-cluster.md). Without them it does not notice that a placement was in another cluster, and takes
what lives there for released. So have it released first.

## Bump PostgreSQL

The tag is in `platform/a2p-database/postgresql.yaml` and in `scripts/with-postgres.sh`, which the
tests use: change both, and run `mise run test`. For a minor version, send the commit and run
`scripts/platform.sh up`.

A new major version does not read the data of the former one, and starts empty beside it: make a
backup first, and after `up` run `setup`, then `restore`. This was not tried yet.

## Use a PostgreSQL that runs elsewhere

`scripts/database.sh` is for the one in the cluster. With another, version 15 or later:

1. As its administrator, create the database, then run
   [`internal/store/roles.sql`](../../internal/store/roles.sql) in it.
2. Give `a2p_server` a password. Create a role that can log in for each person, and grant it `a2p_admin`.
3. Write each connection string to a file only its user can read, with `sslmode=verify-full`:
   `postgres://a2p_server:PASSWORD@HOST:5432/a2p?sslmode=verify-full`. When the service has an authority of its
   own, add `&sslrootcert=FILE`.
4. Run `a2p database migrate` with the string of one of these persons.

Use that service's own backups.

## When something is wrong

| You see | Do |
|---|---|
| `the database does not run` | `scripts/platform.sh status`, then `kubectl --context kind-a2p -n a2p-database describe pod a2p-database-0` |
| `no password in …/admin.url` | `scripts/database.sh setup` |
| `out of shared memory`, `remaining connection slots are reserved`, or `migrate` waits | A session of `a2p_server` holds what you need. Stop the servers. If it stays: [the server's password](run-the-server.md) is in other hands |
| A restore names who is connected | Stop these programs. `a2p serve` is `a2p_server` |
| The namespace `a2p-database` is missing in Argo CD's error | `scripts/platform.sh up`: it makes the namespace and the superuser's password, which Argo CD must not own |
