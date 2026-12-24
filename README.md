---
title: a2p
description: A new project: the development harness is in place, the product is not specified yet.
audience: everyone
---

# a2p

## Status

**Only the development harness exists. What a2p does is not specified yet:** the
binary reports its version and nothing else.

## Documentation

The documentation is in [`docs/`](docs/index.md), sorted on the four
[Diátaxis](https://diataxis.fr/) sections.

| Section | Start with |
|---|---|
| [How-to guides](docs/how-to/index.md) | [Set up a development environment](docs/how-to/development.md), [Plan and track work](docs/how-to/track-work.md), [Cut a release](docs/how-to/release.md) |
| [Reference](docs/reference/index.md) | [Command line](docs/reference/cli.md), [Development harness](docs/reference/harness.md) |
| [Explanation](docs/explanation/index.md) | [Agent workflow](docs/explanation/agent-workflow.md), [Decisions](docs/explanation/decisions/index.md) |
| [Tutorials](docs/tutorials/index.md) | None yet: the first comes with the first command |

## Contributing

The toolchain is pinned with mise, and one task runs the same gates as CI; commits are
[conventional](docs/reference/harness.md#commit-types) and CI checks them. Behaviour is
specified in `openspec/` before it is built, and work is tracked with beads. Start with
[Set up a development environment](docs/how-to/development.md).

## Licence

[MIT](LICENSE). The files copied from other projects keep their own licence: Argo CD in
`platform/argocd/install.yaml` and Crossplane in `platform/crossplane/`, both under
Apache 2.0.
