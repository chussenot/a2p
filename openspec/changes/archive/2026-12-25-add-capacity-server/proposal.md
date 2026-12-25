# Proposal

## Why

Capacity, any resource the platform can create for whoever needs it
([definition](../../../../docs/explanation/providing-resources.md)), can only be obtained
today by a person who knows this repository: which file to edit, for which of three
mechanisms, and where to look to learn whether it worked. An agent has no contract to
discover, no way to ask within limits, and no honest answer to "is it ready?".

## What Changes

- A new command, `a2p serve`: one HTTP server in the existing binary. Agents discover it
  through a UCP profile, then list, request, inspect, change and release Capacity.
- The server's only write is a branch and a merge request in `root/a2p` of the cluster's
  GitLab. The owner merges; GitLab CI, Argo CD and Crossplane provision, as today.
- The status of a Capacity is computed at each read from GitLab and Kubernetes. The server
  stores nothing.
- The first requestable kind, `namespace`, provisioned by Terraform: one JSON file per
  Capacity in `terraform/platform/capacity/`, which the root module reads.
- Shared contracts for every later kind: the lifecycle, the API, the requests, access.
- A credential for the server that GitLab and Kubernetes themselves limit.

## Capabilities

### New Capabilities

- `capacity-lifecycle`: what a Capacity is, its phases, and the evidence each one needs.
- `capacity-api`: the REST operations, their payloads and their errors.
- `capacity-requests`: how a request becomes one merge request, once, whatever is retried.
- `agent-access`: who an agent is, what it may ask for, and what the server itself may do.
- `ucp-discovery`: the UCP profile, negotiation, and what is claimed.
- `serve-command`: the process: configuration, health, logs, timeouts, shutdown.
- `capacity-namespace`: the kind `namespace`, provisioned by Terraform.

### Modified Capabilities

None: there is no spec yet.

## Scope

In: everything above, end to end on the local kind cluster, for Terraform.

Out, on purpose:

- The kinds of Crossplane and Argo CD: `add-capacity-crossplane`, `add-capacity-argocd`.
- Approving, merging, rebasing, closing or editing a merge request; withdrawing a request.
- Running Terraform, writing to Kubernetes, committing to the checkout.
- A database, a queue, a cache on disk, a second daemon, an MCP binding, webhooks.
- ACP endpoints: [ADR-0008](../../../../docs/explanation/decisions/0008-acp-boundary.md).
- Running the server inside the cluster: it is a native binary next to the cluster.

## Impact

- Code: `cmd/a2p`, new packages under `internal/`. No Go dependency is added.
- Terraform: `terraform/platform/` also reads `capacity/*.json`. What exists is unchanged.
- Platform: `platform/a2p/` (the server's read-only identity in Kubernetes) and its
  Application; scripts for the server's credentials and for the end-to-end test.
- Documentation: ADR-0006, ADR-0007 and ADR-0008, a how-to to run the server, a how-to
  to request Capacity, the API reference with its published schemas, the CLI reference.
- Risks: the owner now reviews merge requests written on behalf of agents; releasing a
  namespace destroys what is in it, once merged.
