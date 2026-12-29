# Proposal

## Why

a2p reads one cluster, its own. A trust domain has a cluster of its own, with its Argo CD, its Crossplane and the pods that use what it makes (`prepare-production`), and a cloud's Crossplane works best in a cluster of that cloud. Without this change each cluster needs an a2p, a database and a list of agents of its own, and an agent has to know
which one to ask.

## What Changes

- The configuration can list further clusters, each with an address, an authority and the file of a token that can only `get`. A placement can name one.
- What is made in such a placement is observed there. A cluster that is silent makes its own Capacities `unknown`, and no others.
- An attachment or an access is refused when its namespace is in another cluster than the one its service is used from.
- The cluster of a placement is recorded with its first Capacity, like its account.

## Capabilities

### Modified Capabilities

- `capacity-offerings`: a placement can be in another cluster.
- `serve-command`: `/readyz` says which cluster does not answer.

## Scope

In: the configuration, the clients, the observation, the check of a namespace, the record.

Out:

- How a cluster is made and gets its Argo CD, its runner and its placement: that is `prepare-production`, with the clusters that stand for production.
- A namespace of the code's own offer in another cluster. It is made in `local`. An operator who has another cluster declares an offering of `namespace` for it.
- A service that is reached from another cluster. It needs a network and names that both have.
- An a2p in each cluster that reports to a central one.

## Dependencies

`add-offerings-and-placements`. Nothing from outside: two clusters on one machine are enough.

## Impact

`internal/server/config.go`, `internal/server/{write,health}.go`, `internal/capacity/placement.go`, `internal/runplane`, `internal/store` with a migration, `cmd/a2p/modules.go`, `docs/`.
