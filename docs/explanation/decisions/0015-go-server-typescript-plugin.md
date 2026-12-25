---
title: "ADR-0015: The server stays in Go, and TypeScript is for the Backstage plugin only"
description: Why a2p was not rewritten in TypeScript when Backstage came, and where TypeScript is allowed.
audience: contributors
---

# ADR-0015: The server stays in Go, and TypeScript is for the Backstage plugin only

Status: Accepted.

## Context

Backstage shows what a2p provides. Its plugins are TypeScript, and its backend could host the Capacity API as a plugin too. That would be
one language and one process.

## Decision

- **Go stays for the server and the command.** Nothing of the Capacity API moves into Backstage.
- **TypeScript is allowed in `backstage/` only**: a catalog entity provider, a frontend plugin and a minimal application to test them.
- **Agents work without Backstage.** The plugin reads a2p over HTTP with a credential that can only read
  ([ADR-0017](0017-read-only-catalog-access.md)). a2p does not call Backstage and does not know whether it runs.
- **Node and its package manager are pinned in `mise.toml`**, and the TypeScript gates run inside the existing mise tasks `lint` and `test`;
  `build` stays the Go binary, so the server and its scenarios need no Node.

## Why not TypeScript for everything

- The server exists: 13 decisions, a registry, an outbox, an observer and 437 end-to-end checks. A rewrite would prove nothing new and
  would have to prove all of it again.
- A Backstage backend plugin lives and dies with Backstage, and its upgrades arrive monthly. The API that agents depend on would
  inherit that pace, and an agent would need Backstage to request a namespace.
- The server is one static binary with one dependency. A Node service brings some hundreds of packages into the part that holds the
  GitLab token.

## Consequences

- Two toolchains to pin and to check. The second one is confined to one directory: Node is already pinned for OpenSpec, and deleting
  the directory and the pin of Yarn removes the rest.
- The schema of `docs/catalog/` is the contract between the two. The plugin validates what it reads against it in its tests.
