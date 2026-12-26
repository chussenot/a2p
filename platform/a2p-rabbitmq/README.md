# RabbitMQ requested by agents

`a2p serve` writes here, through merge requests: one file per rabbitmq, `<name>.json`, an Argo CD
Application that installs the chart [`platform/rabbitmq/`](../rabbitmq/) in the namespace
`a2p-rmq-<name>`. Do not edit them by hand. The Application
[`a2p-rabbitmq`](../apps/a2p-rabbitmq.yaml) applies them.

A rabbitmq keeps its queues, their messages and its users on a volume, in one pod and without a
backup, and serves nobody without a password: every pod of the cluster can reach its port, the
connection is not encrypted, and the password is the only protection.
