# PostgreSQL requested by agents

`a2p serve` writes here, through merge requests: one file per postgresql, `<name>.json`, an Argo CD
Application that installs the chart [`platform/postgresql/`](../postgresql/) in the namespace
`a2p-pg-<name>`. Do not edit them by hand. The Application
[`a2p-postgresql`](../apps/a2p-postgresql.yaml) applies them.

A postgresql keeps its database `app` and its users on a volume, in one pod and without a backup,
and serves nobody without a password: every pod of the cluster can reach its port, the connection
is not encrypted, and the password is the only protection.
