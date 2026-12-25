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

The memory is the limit of the pod. One heavy service runs at a time on the machine of this repository, so the proof uses `small`.

## What the spike saw

114 MiB at rest. `rabbitmqctl add_user` and `authenticate_user` took the password on standard input; a wrong password and a deleted user were refused. The image has no command-line AMQP client, and it has the Erlang client `amqp_client` among its plugins: a script of some lines for `escript` reached the broker from another pod with it, and the proof uses that.

## Attachment

The chart `attachment` gets one file of commands for `rabbitmq`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. The password SHALL reach `rabbitmqctl` on standard input, never as an argument.

The Secret has the keys `host`, `port`, `username`, `password`, `vhost`, `url` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-rmq-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-rmq-*`.

## Proof

`scripts/e2e.sh rabbitmq`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the image of RabbitMQ, the Secret as its environment and that script, declares a queue over AMQP, publishes and gets the message; `guest` and a wrong password are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that the service refuses is provoked once, another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
