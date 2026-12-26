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

The memory is the limit of the pod, the storage the size asked for the volume. The storage class decides whether that size is enforced,
and that of this repository's cluster does not: a claim of 16 MiB took 64 MiB in the spike, so a service can fill the node's disk, which
stops every service. That is a limit of the cluster, stated in the documentation, and no load test proves it. Nothing else bounds the
data: a full volume stops the service,
which is then no longer `ready`, and an attachment to it that is released stays `releasing`, as ADR-0014 says of a service that does
not answer, until an operator enlarges or empties the volume. The proof uses `small`: two services of that plan run together from its
step 4, and no other heavy service at that time.

The pod is that of a StatefulSet of one pod, `kafka-0`, with a volume claim, as `add-redis-service` decides for every service: its name does not
change, which the rights of the jobs need, and a pod that does not start stays `reconciling` with the message of a cache that is being installed.

## What the spike saw

With a heap of 192 MB the broker ran out of memory at its start; with 384 MB it used 322 MiB at rest and started in five seconds. A SCRAM user made from a file worked, a wrong password got `Authentication failed`, a client without a credential was disconnected, and a user without a rule got `TopicAuthorizationException`. On a wrong file, `kafka-configs.sh` printed the password in its error.

Segments are 64 MiB instead of Kafka's 1 GiB, so that the retention of seven days can remove something on a volume of 2 GiB; no
size bounds a topic, since the number of topics is the agent's.

## What the chart showed

333 MiB resident at rest and 607 MiB of 768 under six producers without a limit, four consumers, 200 partitions, every compression and the jobs of four
attachments, with the lock below. The commands of Kafka open a port for JMX, on every address and with a random number, unless `KAFKA_JMX_OPTS` is
set: it is set to a blank. The program's directory cannot be written: the settings and what Java unpacks go to a directory in memory. The image declares
`/var/lib/kafka/data` as a volume, so the claim is mounted there and nowhere above. A pod that was killed, unlike one that was stopped, is ready again
after about 13 seconds, when the controller has let its former registration go. While the broker starts, its port is closed: a login never gets a
refusal because the users are not read yet. A full volume ends the broker.

## Attachment

The chart `attachment` gets one file of commands for `kafka`: make or alter the user, verify a login through the address of the Service, drop the user and close its connections. Each can be run
again, and the last counts a user that does not exist as dropped. The password SHALL reach the pod on standard input, and the tool too: the tools of Kafka read their file of settings from `/dev/stdin`, so no file has it. The output of the tool that reads it SHALL be discarded: on a refusal, that tool prints the password.

The login asks about a group with a name of its own each time, which nobody made: with a fixed name, an agent that used it made each later delivery fail. `Group not found` proves the password and the rules, and an answer about authentication or
authorization is a refusal, also when the service has no user at all.

Each tool is a Java of about 95 MiB in the pod. One job at a time has one there, behind a lock: four jobs at once, on a
broker under load, ended the container for lack of memory. A job that does not get the lock is told so and asks again two seconds later, for 50 seconds at least: the wait is in the job, as a command in the pod outlives a job that is killed, and would then replace a newer password. Whoever runs a tool in the pod by hand, the proof included, runs one at a time.

Kafka closes no connection on demand. `connections.max.reauth.ms` and `connections.max.idle.ms` are 30 seconds each, so that their sum is the minute that
`capacity-attachment` gives. Measured: a client that never authenticates again was served for 30.1 seconds, and one that said nothing was closed after 30.0;
after a rotation, producers and a consumer of librdkafka with the former password stopped after 5 seconds, when they had to authenticate again; after a release,
the next request was refused. With the current password, over 100 seconds, no message failed, no consumer left its group, and the median of a
message was 1.5 ms. A login that began before the rotation is the exception: the broker reads the credential at the
first message, so a client that holds back its last one is served for 30 seconds more when it sends it. No setting bounds that wait. Less than 30 seconds would come near the 10 seconds before the end at which some clients authenticate again. A former user whose
attachment is made again under the same name within 30 seconds has its rules again, for what is left of them.

The Secret has the keys `host`, `port`, `bootstrap`, `username`, `password`, `mechanism`, `protocol` and `rotation`.

## Evidence and release

`ready`, `releasing` and `released` are decided as for a `redis`: the Application `a2p-kafka-<name>` and its namespace. The admission policy
that keeps a removed service removed covers `a2p-kafka-*`.

## Proof

`scripts/e2e.sh kafka`, with two agents, follows the first nine steps of the scenario `redis`. A pod in the agent's namespace, with the tools of Kafka and the Secret as its environment, creates a topic, produces and consumes; no credential and a wrong password are refused from there. After the release of the
attachment the service has no connection of that user; after the release of the service its namespace and its volume are gone. The
passwords are searched in GitLab, the database, the answers, the server's log, the logs of the jobs and the log of the service, and
found nowhere. A command that has a password is made to fail once, with the chart's file of commands run as the job runs it (the tool pointed at a node that does not answer); the
commands that end a user are run for one that was never made and for one already dropped; another port of the pod is tried from a pod of the cluster, and the pod is deleted
once: its successor serves the delivered credential. The synchronization policy of the Application is that of a cache.
