# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `pg`. File `platform/a2p-postgresql/<name>.json`: an Application `a2p-pg-<name>` of the chart `platform/postgresql`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`. Its parent is the Application `a2p-postgresql`. The namespace is `a2p-pg-<name>`, the
Service `postgresql` on port 5432. `connection` is `{"host": "postgresql.a2p-pg-<name>.svc", "port": 5432}`.

| Plan | Memory | Storage |
|---|---|---|
| `small` | 256 MiB | 1024 MiB |
| `medium` | 1024 MiB | 4096 MiB |

The memory is the limit of the pod. One heavy service runs at a time on the machine of this repository, so the proof uses `small`.

## What the spike saw

79 MiB at rest with 32 MB of shared buffers. The superuser connects through the socket without a password, and is refused from the network. A role with `SET role` created a table owned by `app_owner`, and the table stayed after `DROP ROLE`. A failing `CREATE ROLE ... PASSWORD` left nothing in the log once `log_min_error_statement` was `panic` for the session. The role could connect to `postgres`: the chart revokes that.

## Attachment

The chart `attachment` gets one file of commands for `postgresql`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. For the statement that has the password, the job SHALL turn off the logging of statements and of failed statements in its own session.

The Secret has the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-pg-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-pg-*`.

## Proof

`scripts/e2e.sh postgresql`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with `psql` and the Secret as its environment, creates a table, inserts and reads; a wrong password and the superuser are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that the service refuses is provoked once, another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
