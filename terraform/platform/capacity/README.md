# Namespaces requested by agents

`a2p serve` writes here, through merge requests: one file per namespace, `<name>.json`, unless
its configuration has an offering for namespaces: then a new one is in `capacity/terraform/`
and has a state of its own. Do not edit them by hand. To provide a namespace yourself, add an entry to
[`capacity.tf`](../capacity.tf).

`team-a.json` makes the namespace `a2p-ns-team-a`, with its owner as an annotation:

```json
{"owner": "alice", "parameters": {"cpu_millicores": 500, "memory_mib": 512, "pods": 5}}
```

All of these fields are required, no other is allowed, and the numbers are whole and
positive. The name matches `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`. Terraform refuses to plan
anything while a file is not so, and names it.
