# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `rmq`. File `platform/a2p-rabbitmq/<name>.json`: an Application `a2p-rmq-<name>` of the chart `platform/rabbitmq`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`. Its parent is the Application `a2p-rabbitmq`. The namespace is `a2p-rmq-<name>`, the
Service `rabbitmq` on port 5672. `connection` is `{"host": "rabbitmq.a2p-rmq-<name>.svc", "port": 5672}`.

| Plan | Memory | Storage |
|---|---|---|
| `small` | 384 MiB | 1024 MiB |
| `medium` | 1024 MiB | 4096 MiB |

The memory is the limit of the pod, the storage the size asked for the volume. The storage class decides whether that size is enforced,
and that of this repository's cluster does not: a claim of 16 MiB took 64 MiB in the spike, so a service can fill the node's disk, which
stops every service. That is a limit of the cluster, stated in the documentation, and no load test proves it. Nothing else bounds the
data: a full volume stops the service,
which is then no longer `ready`, and an attachment to it that is released stays `releasing`, as ADR-0014 says of a service that does
not answer, until an operator enlarges or empties the volume. The proof uses `small`: two services of that plan run together from its
step 4, and no other heavy service at that time.

The pod is that of a StatefulSet of one pod, `rabbitmq-0`, with a volume claim, as `add-redis-service` decides for every service: its name does not
change, which the rights of the jobs need, and a pod that does not start stays `reconciling` with the message of a cache that is being installed.

RabbitMQ keeps its data under its node name. The chart fixes it to `rabbit@localhost`: with the host name of the pod, `rabbitmqctl` looks for
the node at the address of the pod, where the ports of Erlang are not open. The successor of a deleted pod finds the users and the queues
under the same name; to change it later loses them. The user `guest` is never made, by a file of definitions without it; the mechanism
`ANONYMOUS`, which the broker offers by default, is off, and so is every plugin.

## What the spike saw

114 MiB at rest. `rabbitmqctl add_user` and `authenticate_user` took the password on standard input; a wrong password and a deleted user were refused. The image has no command-line AMQP client, and it has the Erlang client `amqp_client` among its plugins: some lines of Erlang reached the broker from another pod with it, and the proof uses that.

## Attachment

The chart `attachment` gets one file of commands for `rabbitmq`: make or alter the user, verify a login through the address of the Service, delete the user and then close its connections. The login
is over AMQP, with those lines given to `erl` as an argument and the password on its standard input: `authenticate_user` does not go through the Service. Each can be run
again, and the last counts a user that does not exist as dropped. The password SHALL reach `rabbitmqctl` on standard input, never as an argument.

One job at a time is at work in the pod, as for a `kafka`: the `rabbitmqctl` of four rotations at once ended a pod of 384 MiB. A rotation waits 11 seconds between
the new password and the end of the connections, without the lock: a client of AMQP 1.0 has the 10 seconds of `handshake_timeout` between its login and the opening
of its connection, which no list shows until then. The end of the connections is asked again each second, as a client that does not answer keeps one that was asked to end once.

The Secret has the keys `host`, `port`, `username`, `password`, `vhost`, `url` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-rmq-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-rmq-*`.

## Proof

`scripts/e2e.sh rabbitmq`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the image of RabbitMQ, the Secret as its environment and that script, declares a queue over AMQP, publishes and gets the message; `guest` and a wrong password are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that has a password is made to fail once, with the chart's file of commands run as the job runs it (the tool pointed at a node that does not answer); the
commands that end a user are run for one that was never made and for one already dropped; another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
