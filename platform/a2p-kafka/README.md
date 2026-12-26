# Kafka requested by agents

`a2p serve` writes here, through merge requests: one file per kafka, `<name>.json`, an Argo CD
Application that installs the chart [`platform/kafka/`](../kafka/) in the namespace
`a2p-kafka-<name>`. Do not edit them by hand. The Application
[`a2p-kafka`](../apps/a2p-kafka.yaml) applies them.

A kafka keeps its topics, their messages and its users on a volume, in one pod and without a
backup, and serves nobody without a password: every pod of the cluster can reach its port, the
connection is not encrypted, and the password is the only protection.
