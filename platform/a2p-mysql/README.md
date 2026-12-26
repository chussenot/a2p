# MySQL requested by agents

`a2p serve` writes here, through merge requests: one file per mysql, `<name>.json`, an Argo CD
Application that installs the chart [`platform/mysql/`](../mysql/) in the namespace
`a2p-mysql-<name>`. Do not edit them by hand. The Application
[`a2p-mysql`](../apps/a2p-mysql.yaml) applies them.

A mysql keeps its database `app` and its users on a volume, in one pod and without a backup,
and serves nobody without a password: every pod of the cluster can reach its port, a2p does not
encrypt the connection, and the password is the only protection.
