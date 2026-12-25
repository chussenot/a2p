# Design

The model is that of ADR-0014 and of `add-redis-service`: this kind follows `redis` wherever this document says nothing.

## The kind

Prefix `kafka`. File `platform/a2p-kafka/<name>.json`: an Application `a2p-kafka-<name>` of the chart `platform/kafka`, with the values
`name`, `owner`, `plan`, `memoryMiB` and `storageMiB`. Its parent is the Application `a2p-kafka`. The namespace is `a2p-kafka-<name>`, the
Service `kafka` on port 9092. `connection` is `{"host": "kafka.a2p-kafka-<name>.svc", "port": 9092}`.

| Plan | Memory | Storage |
|---|---|---|
| `small` | 768 MiB | 2048 MiB |
| `medium` | 2048 MiB | 8192 MiB |

The memory is the limit of the pod. One heavy service runs at a time on the machine of this repository, so the proof uses `small`.

## What the spike saw

With a heap of 192 MB the broker ran out of memory at its start; with 384 MB it used 322 MiB at rest and started in five seconds. A SCRAM user made from a file worked, a wrong password got `Authentication failed`, a client without a credential was disconnected, and a user without a rule got `TopicAuthorizationException`. On a wrong file, `kafka-configs.sh` printed the password in its error.

## Attachment

The chart `attachment` gets one file of commands for `kafka`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. The password SHALL reach the pod on standard input, be written to a file in memory that is removed at once, and the output of the tool that reads it SHALL be discarded: on a refusal, that tool prints the password.

The Secret has the keys `host`, `port`, `bootstrap`, `username`, `password`, `mechanism`, `protocol` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-kafka-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-kafka-*`.

## Proof

`scripts/e2e.sh kafka`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the tools of Kafka and the Secret as its environment, creates a topic, produces and consumes; no credential and a wrong password are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that the service refuses is provoked once, another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
