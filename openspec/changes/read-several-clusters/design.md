# Design

Taken out of `prepare-production`, whose other parts need environments and people of the company. The decision is [ADR-0025](../../../docs/explanation/decisions/0025-several-clusters.md).

## Configuration

```json
{
  "kubernetes": {"url": "https://kubernetes.default.svc", "ca_file": "…", "token_file": "…"},
  "clusters": {
    "gcp-dev": {"url": "https://10.4.0.2", "ca_file": "/etc/a2p/gcp-dev/ca.crt", "token_file": "/etc/a2p/gcp-dev/token"}
  },
  "placements": [
    {"name": "gcp-dev-eu", "provider": "gcp", "cluster": "gcp-dev", "account": "example-dev", "region": "europe-west1", "residency": "eu", "environment": "development"},
    {"name": "k8s-gcp-dev", "provider": "kubernetes", "cluster": "gcp-dev", "environment": "development", "argocd": {"…": "…"}}
  ]
}
```

- `kubernetes` stays what it is: the cluster of `local`, and of every placement that names no other one.
- The cluster is a name, not an address in each placement, because two placements of one cluster must be known to be in the same one.
- For a cloud, `cluster` is where its Crossplane runs, and where the pods are that use what it makes: the identity provider that trusts this cluster is prepared in that account (`cloud-placement`). A placement of the module `terraform-aws` has the second meaning only.
- Each cluster is checked at the start as `kubernetes` is: an `https` address, a file with an authority, a token that is not empty. A placement that names a cluster which is not in the list, and `local` with a cluster, prevent the start. A cluster that no placement names does not: it is how one is added.
- The token is read again at each call, as today, so a renewal needs no restart. Who renews it is a matter of that cluster: a2p has no right there but `get`.

## Clients

The server has a client for each cluster. It gives a module, with the question about one Capacity, what reads the cluster of that Capacity's placement, and nothing else. Until now a module had the one client from its construction. So no module can ask the wrong cluster. That is version 4 of the contract of modules: one of the version before would not start.

The rights of the token are those of `platform/a2p/access.yaml`, applied in the other cluster by whoever prepares it.

## One silent cluster

A call that is not answered ends after ten seconds, and the look at that Capacity asks no more. Each Capacity is looked at once a minute, by four observers. So 24 Capacities in a dead cluster would take all the time of the observers, and with more the others would be observed late: after three minutes they would be `unknown` too. A cluster that answers after nine seconds is worse than one that does not answer.

So each cluster has four observers of its own, which take no Capacity of another one. However slow a cluster is, it holds up only what is in it. Idle, they ask the database once a second, which is nothing.

The first version of this change had a memory instead: a call that was not answered in time made every call to that cluster fail at once for 30 seconds. The review showed that one path that hangs in a healthy cluster then made all its Capacities `unknown`, and that a slow cluster was never remembered.

## Namespaces

`attachment` and `access` name a namespace by the parameter `namespace`. At the acceptance, the placement of that Capacity is known from its latest request. Its cluster must be that of the placement of the service. If not: `invalid_parameters` at `$.parameters.namespace`, before anything is recorded, with the message that the service cannot be reached from this namespace. It names no cluster and no placement.

An agent learns that way that two of its Capacities are not in one cluster. That is no secret: it owns both, and it has to choose another namespace. Where its policy opens placements in both clusters, a `namespace` is always made in the first one, so an agent should work in one cluster: the how-to says it to the operator. A parameter with which an agent chooses would be a choice of the place.

A file that a person merges by hand can still name both. Then the attachment's job does not find the namespace, and the phase is `failed`, as for a namespace that does not exist.

## The record

The table `placement` gets the column `cluster`, empty for the cluster of a2p. A name that was used for another cluster prevents the start, like another account: otherwise every Capacity of the former cluster would be absent, and those whose release was merged would be `released`, although they are there.

The address of a cluster can change under its name, as that of `kubernetes` can: a cluster that was built again has another one. That this is the same place is the operator's word.

That is checked at the start. A server that runs already, with the former configuration, would still look elsewhere for what a newer one makes in a placement whose cluster was changed before its first Capacity. So what a server says to the database that it can read has the place of each name, and it is given no Capacity whose placement stands for another one. It also refuses each request that writes, with 503, as long as it has such a name.

A server of the version before runs on this schema during a rollout, and records nothing in the column. It refuses a configuration with `clusters` at its start. But with the former file it runs, has a placement under the same name without its cluster, and would call what is made there `released`. No code of this change can correct that: a placement that goes to another cluster gets a new name, and nobody goes back to that version while something lives in another cluster. The how-to says both.

## Health

`/readyz` has a line for each further cluster, `kubernetes/<name>`. It is 503 when one does not answer, as it is for people and alerts. `/servez`, which a balancer asks, does not look at any cluster.

The metrics get no new label. In `a2p_upstream_call_duration_seconds`, the value of `system` is `kubernetes/<name>` for a further cluster, and the alert for a refused credential takes it too. A silent cluster is evidence, not an observation that failed, so the age of the observations does not show it. The number of `unknown` Capacities by placement does, and gets an alert, `A2pCannotSee`.

## Failure

| What | Seen as |
|---|---|
| Another cluster is silent | Its Capacities are `unknown` at the next look; `/readyz` names it; the alert `A2pCannotSee` fires after ten minutes |
| A creation in the silent cluster | 503 `upstream_unavailable`, as when the cluster of a2p is silent: nobody can say whether the name is free. A change or a release is accepted |
| Its token was refused | The same as for a silent one, but the message says *refused*, and the alert for a refused credential fires after five minutes. A creation gets 502 `upstream_refused` |
| A cluster is taken out of the list while a placement names it | The server does not start |
| The placement is taken out too, and Capacities live there | The server does not start, as today |

## Security

a2p gets one more token that can only `get`, per cluster. Someone who takes over a2p can then read in every cluster what `platform/a2p/access.yaml` lists, which has no Secret in it, and write in none.

## Alternatives not kept

See the ADR: an a2p in each cluster, an agent in each cluster that reports, one Argo CD for all clusters.

## Acceptance

1. A configuration without `clusters` behaves as before, byte for byte in what it answers and writes.
2. Two clusters: a Capacity in each is observed in its own; one is silent, and the other's stay as they are and are observed as often as before.
3. An attachment and an access across two clusters are refused, and nothing is recorded.
4. A used placement that names another cluster prevents the start.
5. On the machine, with two kind clusters: a `redis` in the second one, attached to a namespace there.
