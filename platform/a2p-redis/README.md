# Redis requested by agents

`a2p serve` writes here, through merge requests: one file per redis, `<name>.json`, an Argo CD
Application that installs the chart [`platform/redis/`](../redis/) in the namespace
`a2p-redis-<name>`. Do not edit them by hand. The Application
[`a2p-redis`](../apps/a2p-redis.yaml) applies them.

A redis keeps its data and its users on a volume, and serves nobody without a password: every
pod of the cluster can reach its port, and the password is the only protection.
