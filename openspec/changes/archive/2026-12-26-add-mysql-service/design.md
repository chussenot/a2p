# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `mysql`. File `platform/a2p-mysql/<name>.json`: an Application `a2p-mysql-<name>` of the chart `platform/mysql`, with the values
`name`, `owner`, `plan`, `memoryMiB`, `storageMiB` and `maxConnections`. Its parent is the Application `a2p-mysql`. The namespace is `a2p-mysql-<name>`, the
Service `mysql` on port 3306. `connection` is `{"host": "mysql.a2p-mysql-<name>.svc", "port": 3306}`.

| Plan | Memory | Storage | Connections |
|---|---|---|---|
| `small` | 512 MiB | 2048 MiB | 30 |
| `medium` | 1536 MiB | 8192 MiB | 100 |

The memory is the limit of the pod, the storage the size asked for the volume. The storage class decides whether that size is enforced,
and that of this repository's cluster does not: a claim of 16 MiB took 64 MiB in the spike, so a service can fill the node's disk, which
stops every service. That is a limit of the cluster, stated in the documentation, and no load test proves it. Nothing else bounds the
data: a full volume stops the service,
which is then no longer `ready`, and an attachment to it that is released stays `releasing`, as ADR-0014 says of a service that does
not answer, until an operator enlarges or empties the volume. The proof uses `small`: two services of that plan run together from its
step 4, and no other heavy service at that time.

The pod is that of a StatefulSet of one pod, `mysql-0`, with a volume claim, as `add-redis-service` decides for every service: its name does not
change, which the rights of the jobs need, and a pod that does not start stays `reconciling` with the message of a cache that is being installed.

## What the spike saw

198 MiB at rest with a buffer pool of 64 MB and the performance schema off. With `MYSQL_ROOT_HOST=localhost`, `root` exists for `localhost` only and was refused from another pod. `mysqladmin ping` on the socket answered during the first start, five seconds in: readiness must use TCP. `DROP USER` left the tables.

The chart, with the pool of its plan, rests at 141 MiB resident of 512. It has two settings the spike had not, without which thirty connections
at work ended the container for lack of memory: an eighth of the memory for temporary tables, and a thirty-second for the buffer of the
log. The binary log is off: nothing reads it, and it would fill the volume.

## Attachment

The chart `attachment` gets one file of commands for `mysql`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. The statement that has the password SHALL reach the `mysql` client on standard input, never as an argument.

The Secret has the keys `host`, `port`, `username`, `password`, `database`, `url` and `rotation`.

MySQL reads the account when a login begins, and leaves 10 seconds to end it: one that began with the former password was accepted after the rotation, and served without end.
So the job ends the logins in progress with the connections of the user, once: other pods begin logins all the time, and none may keep a rotation from ending.
A login of another attachment that is in progress at that moment fails, and works when it is tried again.

A view, routine, trigger or event keeps the account that made it as its definer: after the release of that attachment it fails until
it is made again, and a trigger then fails the writes to its table. That is a stated limit. When every connection of the plan is in use
at a rotation, the login that verifies the new password is refused: the attachment is `reconciling`, then `degraded`, and logins with
the former password fail; the remedy is a freed connection and another rotation. This follows from the rules of an attachment and is not tested.

MySQL makes a certificate of its own at its first start, and the spike's client used it without verifying it: a2p gives no way to
verify it, so the password stays the only protection. A client that refuses TLS has to ask for the
server's public key, until the server has seen one complete login of that user since its start.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-mysql-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-mysql-*`.

## Proof

`scripts/e2e.sh mysql`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the `mysql` client and the Secret as its environment, creates a table, inserts and reads; a wrong password and `root` are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that has a password is made to fail once, with the chart's file of commands run as the job runs it (the creation of a user that exists); the
commands that end a user are run for one that was never made and for one already dropped; another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
