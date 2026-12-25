# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `mysql`. File `platform/a2p-mysql/<name>.json`: an Application `a2p-mysql-<name>` of the chart `platform/mysql`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`. Its parent is the Application `a2p-mysql`. The namespace is `a2p-mysql-<name>`, the
Service `mysql` on port 3306. `connection` is `{"host": "mysql.a2p-mysql-<name>.svc", "port": 3306}`.

| Plan | Memory | Storage |
|---|---|---|
| `small` | 512 MiB | 2048 MiB |
| `medium` | 1536 MiB | 8192 MiB |

The memory is the limit of the pod. One heavy service runs at a time on the machine of this repository, so the proof uses `small`.

## What the spike saw

198 MiB at rest with a buffer pool of 64 MB and the performance schema off. With `MYSQL_ROOT_HOST=localhost`, `root` exists for `localhost` only and was refused from another pod. `mysqladmin ping` on the socket answered during the first start, five seconds in: readiness must use TCP. `DROP USER` left the tables.

## Attachment

The chart `attachment` gets one file of commands for `mysql`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. The statement that has the password SHALL reach the `mysql` client on standard input, never as an argument.

The Secret has the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-mysql-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-mysql-*`.

## Proof

`scripts/e2e.sh mysql`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the `mysql` client and the Secret as its environment, creates a table, inserts and reads; a wrong password and `root` are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that the service refuses is provoked once, another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
