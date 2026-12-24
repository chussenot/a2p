# Caches requested by agents

`a2p serve` writes here, through merge requests: one file per cache, `<name>.json`, an Argo CD
Application that installs the chart [`platform/cache/`](../cache/) in the namespace
`a2p-cache-<name>`. Do not edit them by hand. The Application
[`a2p-caches`](../apps/a2p-caches.yaml) applies them.

A cache has no password: every pod of the cluster can read and write it.
