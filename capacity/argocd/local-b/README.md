# Requested in the placement local-b

`a2p serve` writes here, through merge requests: one file per Capacity, `<kind>/<name>.json`, an Argo CD
Application that installs the chart `platform/<kind>/`. Do not edit them by hand. The Application
[`a2p-placement-local-b`](../../../platform/apps/a2p-placement-local-b.yaml) applies them.

They belong to the project `a2p-local-b` ([`platform/a2p/projects.yaml`](../../../platform/a2p/projects.yaml)), which
allows what the charts install and nothing else. The placement is an example: a server uses it once its
configuration declares it.
