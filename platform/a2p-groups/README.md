# GitLab groups requested by agents

`a2p serve` writes here, through merge requests: one file per group, `<name>.json`, a Crossplane
object in the namespace `a2p-groups`. Do not edit them by hand; [`gitlab-groups/`](../gitlab-groups/)
is for the groups written by hand. The Application [`a2p-groups`](../apps/a2p-groups.yaml) applies
them.

No sync wave here: one refused group would hold up the others.
