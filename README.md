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
the rest: Terraform for a namespace, Crossplane for a GitLab group, Argo CD for a cache.

It is proven on the kind cluster of this repository, not yet anywhere else. Start with
[Run the server](docs/how-to/run-the-server.md); its behaviour is specified in
[`openspec/specs/`](openspec/specs/).

## Documentation

The documentation is in [`docs/`](docs/index.md), sorted on the four
[Diátaxis](https://diataxis.fr/) sections.

| Section | Start with |
|---|---|
| [How-to guides](docs/how-to/index.md) | [Run the server](docs/how-to/run-the-server.md), [Request a Capacity](docs/how-to/request-capacity.md), [Set up a development environment](docs/how-to/development.md), [Plan and track work](docs/how-to/track-work.md), [Cut a release](docs/how-to/release.md) |
| [Reference](docs/reference/index.md) | [Command line](docs/reference/cli.md), [Capacity API](docs/reference/capacity-api.md), [Development harness](docs/reference/harness.md) |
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
