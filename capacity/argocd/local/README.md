# Requested in the placement local

`a2p serve` writes here, through merge requests: one file per Capacity, `<kind>/<name>.json`, an Argo CD
Application that installs the chart `platform/<kind>/`. Do not edit them by hand. The Application
[`a2p-placement-local`](../../../platform/apps/a2p-placement-local.yaml) applies them.

These are of the plans that the operator declares. What a2p itself offers is in `platform/a2p-<kind>/`.
