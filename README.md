---
title: a2p
description: An HTTP server through which agents request platform capacity, by merge request.
audience: everyone
---

# a2p

## Status

`a2p serve` is an HTTP server through which software agents discover, request, inspect, change
and release [Capacity](docs/explanation/providing-resources.md). It provisions nothing itself: each
request becomes a merge request in GitLab, which a person accepts, and an existing mechanism does
the rest: Terraform for a namespace, Crossplane for a GitLab group, Argo CD for a cache, for a
redis, postgresql, mysql, rabbitmq or kafka, and for the credential of one.

A2P is the control plane in front of these tools. It knows each agent by an id that never changes, and what it may ask
for; it records every request before GitLab hears of it, follows it until the resource works, and
keeps the history. GitLab's `main` stays the only description of what must exist:
[how the parts fit together](docs/explanation/control-plane.md).

It is proven on the kind cluster of this repository, not yet anywhere else. Its behaviour is specified in
[`openspec/specs/`](openspec/specs/).

## Try it

```bash
mise install
scripts/platform.sh up          # a kind cluster with GitLab, Argo CD, Crossplane and PostgreSQL: about 10 minutes
```

Then [set up the database](docs/how-to/run-the-database.md) and [the server](docs/how-to/run-the-server.md), and
[request a Capacity](docs/how-to/request-capacity.md).

| To | Read |
|---|---|
| Understand who decides what | [The capacity control plane](docs/explanation/control-plane.md) |
| Start, change or remove the platform; renew its tokens | [Run the platform](docs/how-to/run-platform.md) |
| Keep the records: backup, restore, upgrade | [Run the database](docs/how-to/run-the-database.md) |
| Configure, start and repair the server | [Run the server](docs/how-to/run-the-server.md), [in the cluster](docs/how-to/run-a2p-in-the-cluster.md) |
| Give an agent an identity, a policy and a token, or stop it | [Manage agents](docs/how-to/manage-agents.md) |
| Show every Capacity in your Backstage | [Show Capacity in Backstage](docs/how-to/show-capacity-in-backstage.md) |
| See who asked for what, and what became of it | [Read the history](docs/how-to/read-the-history.md) |
| Bring back what was lost | [Recover from a loss](docs/how-to/recover.md) |
| Write an agent | [Capacity API](docs/reference/capacity-api.md) |
| Know what a stolen token can do | [Run the server](docs/how-to/run-the-server.md#if-a-token-of-the-server-is-stolen) |

## Documentation

The documentation is in [`docs/`](docs/index.md), sorted on the four
[Diátaxis](https://diataxis.fr/) sections.

| Section | Start with |
|---|---|
| [How-to guides](docs/how-to/index.md) | [Run the server](docs/how-to/run-the-server.md), [Request a Capacity](docs/how-to/request-capacity.md), [Set up a development environment](docs/how-to/development.md), [Plan and track work](docs/how-to/track-work.md), [Cut a release](docs/how-to/release.md) |
| [Reference](docs/reference/index.md) | [Command line](docs/reference/cli.md), [Capacity API](docs/reference/capacity-api.md), [Catalog API](docs/reference/catalog.md), [Backstage integration](docs/reference/backstage.md), [Development harness](docs/reference/harness.md) |
| [Explanation](docs/explanation/index.md) | [Agent workflow](docs/explanation/agent-workflow.md), [Decisions](docs/explanation/decisions/index.md) |
| [Tutorials](docs/tutorials/index.md) | None yet |

## Contributing

The toolchain is pinned with mise, and one task runs the same gates as CI; commits are
[conventional](docs/reference/harness.md#commit-types) and CI checks them. Behaviour is
specified in `openspec/` before it is built, and work is tracked with beads. Start with
[Set up a development environment](docs/how-to/development.md).

## Licence

[MIT](LICENSE). The files copied from other projects keep their own licence: Argo CD in
`platform/argocd/install.yaml` and Crossplane in `platform/crossplane/`, both under
Apache 2.0.
