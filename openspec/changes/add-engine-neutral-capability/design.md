# Design

Decision: [ADR-0023](../../../docs/explanation/decisions/0023-engine-neutral-capability.md).

## Contract

A kind:

```json
{"kind": "redis", "description": "…", "connects_by": "attachment",
 "parameters": [{"name": "plan", "type": "string", "required": true, "immutable": true, "description": "…",
                 "values": ["small", "tiny"],
                 "plans": [{"plan": "small", "description": "128 MiB …"},
                           {"plan": "tiny", "description": "64 MiB …", "region": "eu-west-1", "residency": "eu"}]}]}
```

`region` and `residency` are those of the placement that this agent would get, and absent for a placement without them, as `local`. No account, no name of a placement.

A Capacity:

```json
{"id": "redis.orders", "kind": "redis", "name": "orders", "owner": "alice", "phase": "ready", "reason": "ready",
 "parameters": {"plan": "small"},
 "conditions": [{"type": "Accepted", "status": "True", "reason": "on_main", "message": "…"}, …],
 "connection": {"interface": "redis", "attributes": {"host": "redis.a2p-redis-orders.svc", "port": 6379}},
 "change": {…}, "observed_at": "…"}
```

An attachment to it has `{"interface": "redis", "secret": {"namespace": "…", "name": "…", "keys": […]}}`.

| | `2026-12-24` | `2026-12-25` | `2027-01-01` |
|---|---|---|---|
| Kinds | 3 | 9 | 9, and each later one |
| `provisioner`, `source`, `resources` | yes | yes | no |
| `values`, `immutable` | no | yes | yes |
| Way to connect | – | `attachable` | `connects_by` |
| `connection` | – | two closed forms | one open form |
| Description of plans | – | in a text | `plans` |
| `in_use` | 403 | yes | yes |
| `execution` in the history | `pipeline`, `url`; only for pipelines | the same | `id`, `began_at`, `ended_at`; for every engine |

In the open form, `interface` matches `^[a-z][a-z0-9-]*$`, a name of an attribute `^[a-z][a-z0-9_]*$`, and a value is a string or a whole number. The schema says that lists of kinds, reasons, interfaces and attributes can grow, and that a client must accept names it does not know.

`provisioner` of the former versions, when offerings of a kind have different modules: for a Capacity the engine of the module that made it; for a kind the engine of the first offering this agent can use.

## Internal contract

`source` keeps its four values in the former versions: it names the system that a fact was read from. The document of a Terraform job is read from GitLab, so its source is `gitlab`, also for a resource in a cloud.

`Module.Connection` returns `Connection{Interface, Attributes, Secret}`. The handlers turn that into the two closed forms for `2026-12-25`: `host` and `port` from the attributes. A connection without both does not exist for a former version; a kind with such a connection belongs to `2027-01-01`.

The handlers already get the negotiated version. One function per version makes a Capacity and a kind; they are the only place that knows a difference.

## a2p-xrn

`checkReferences` gets the version. A reference to a Capacity whose kind it lacks has the answer of a reference to one that does not exist. A test kind of `2027-01-01`, attachable, shows it.

## Security

The new version says less than the others. `region` is told only for plans the agent may use. A test asks as an agent without a placement, and searches the answers for its name, its account and its region.

## Migration and compatibility

None in the database. An agent whose profile declares all three gets `2027-01-01` at the next reading of its profile, at most one hour later; one that declares the former ones sees no difference. Tests compare the answers of the former versions, for each operation, with samples made before this change.

## Tests

Schemas and samples per version; the three versions side by side, with two servers; each of the nine kinds: attributes as its description says.

## Acceptance

1. In no answer of `2027-01-01` that is for programs is there `argocd`, `crossplane`, `terraform`, `kubernetes` or `gitlab`, apart from the kind `gitlab-group` and addresses.
2. The samples of the former versions are the same, byte for byte.
3. A test kind that is added later is served in `2027-01-01` without a change of a schema.
