# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `pg`. File `platform/a2p-postgresql/<name>.json`: an Application `a2p-pg-<name>` of the chart `platform/postgresql`, with the values
`name`, `owner`, `plan`, `memoryMiB`, `storageMiB` and `maxConnections`. Its parent is the Application `a2p-postgresql`. The namespace is `a2p-pg-<name>`, the
Service `postgresql` on port 5432. `connection` is `{"host": "postgresql.a2p-pg-<name>.svc", "port": 5432}`.

| Plan | Memory | Storage | Connections |
|---|---|---|---|
| `small` | 256 MiB | 1024 MiB | 30 |
| `medium` | 1024 MiB | 4096 MiB | 100 |

The memory is the limit of the pod, the storage the size asked for the volume. The storage class decides whether that size is enforced,
and that of this repository's cluster does not: a claim of 16 MiB took 64 MiB in the spike, so a service can fill the node's disk, which
stops every service. That is a limit of the cluster, stated in the documentation, and no load test proves it. Nothing else bounds the
data: a full volume stops the service,
which is then no longer `ready`, and an attachment to it that is released stays `releasing`, as ADR-0014 says of a service that does
not answer, until an operator enlarges or empties the volume. The proof uses `small`: two services of that plan run together from its
step 4, and no other heavy service at that time.

The pod is that of a Deployment that replaces it rather than adding one, with one volume claim and a progress deadline of two minutes,
as `add-redis-service` decides for every service: so a pod that does not start is `degraded`, as a cache's.

## What the spike saw

79 MiB at rest with 32 MB of shared buffers. A session of an attachment's role starts as `app_owner` and stays so after `RESET ROLE`;
`SET ROLE NONE` gives the role itself, which can then own a table. After a grant to the role, `REASSIGN OWNED` and `DROP ROLE` failed on
"privileges for table", and passed with `DROP OWNED` in between; both tables then belonged to `app_owner`. `DROP ROLE` and
`REASSIGN OWNED` of a role that does not exist are errors: the script looks first. The superuser connects through the socket without a password, and is refused from the network. A role with `SET role` created a table owned by `app_owner`, and the table stayed after `DROP ROLE`. A failing `CREATE ROLE ... PASSWORD` left nothing in the log once `log_min_error_statement` was `panic` for the session. The role could connect to `postgres`: the chart revokes that.

## Attachment

The chart `attachment` gets one file of commands for `postgresql`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. For the statement that has the password, the job SHALL turn off the logging of statements and of failed statements in its own session.

The Secret has the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

The end of an attachment is `REASSIGN OWNED` to `app_owner`, then `DROP OWNED`, which revokes what was granted to the role, then
`DROP ROLE`. When every connection of the plan is in use at a rotation, the login that verifies the new password is refused: the
attachment is `reconciling`, then `degraded`, and logins with the former password fail, as in the row of `add-redis-service` for a job
that stops after it altered the user; the remedy is a freed connection and another rotation. This follows from the rules of an attachment and is not tested.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-pg-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-pg-*`.

## Proof

`scripts/e2e.sh postgresql`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with `psql` and the Secret as its environment, creates a table, inserts and reads; a wrong password and the superuser are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that the service refuses is provoked once, by the image's script run with a user name that the service refuses; the script
that ends a user is run for one that was never made and for one already dropped; another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
