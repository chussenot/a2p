---
title: Set up a development environment
description: Install the pinned toolchain with mise, run the CI gate locally, work in a Claude Code cloud session, and bump a pinned tool.
audience: contributors
---

# Set up a development environment

Every tool the project uses is pinned in [`mise.toml`](../../mise.toml) and
installed from [`mise.lock`](../../mise.lock), which records each download URL and
its sha256 for Linux and macOS. The tasks below are the same ones CI runs. The full
list of tasks and tools is in the [harness reference](../reference/harness.md).

## On your machine

1. Install [mise](https://mise.jdx.dev/getting-started.html), version 2026.12.10
   or newer (`mise.toml` refuses an older one).
2. From the repository root, trust the configuration and install the tools:

    ```bash
    mise trust
    mise install
    ```

3. Run the whole gate, serially, as CI does:

    ```bash
    mise run check
    ```

    It runs `commits-check`, `fmt-check`, `lint`, `lint-scripts`, `test`,
    `openspec-check`, `build`, `check-docs` and `docs-build`. A green `mise run check` is a green CI run.

4. Bootstrap the issue tracker database from the committed export, activate the
   git hooks in `.beads/hooks/`, and create pact's local state:

    ```bash
    bd bootstrap
    bd hooks install --beads
    pact init --no-commit
    pact doctor
    ```

5. If you use Claude Code, accept the Ponytail plugin when Claude Code offers it:
   `.claude/settings.json` declares its marketplace, pinned to a tag, and enables
   it for this repository.

`mise run build` writes `dist/a2p`, stamped with `git describe`:

```bash
./dist/a2p version
```

## In a Claude Code cloud session

Nothing to do. [`.claude/hooks/session-start.sh`](../../.claude/hooks/session-start.sh)
runs before the session's first command and:

1. installs the pinned mise, checked against its sha256;
2. runs `mise install` from `mise.lock` and puts mise's shims on `PATH`;
3. builds the beads database from `.beads/issues.jsonl`, activates the git hooks and
   creates pact's local state;
4. installs the Ponytail plugin at user scope, if it is not installed yet;
5. starts the Docker daemon, which nothing else starts there, and the
   [kind cluster](run-containers.md#start-the-cluster) if the environment sets
   `A2P_KIND=up`, with [Argo CD, Crossplane and GitLab](run-platform.md) if it sets
   `A2P_KIND=platform`;
6. removes the Go build cache entries unused for 120 minutes;
7. starts the [resource sampler](manage-resources.md);
8. hands the session `bd prime`'s workflow context, the result of a network probe,
   and the state of Docker and of the disk.

A fresh container takes about 15 seconds; a snapshotted one about 4. The hook does
nothing outside the cloud (`CLAUDE_CODE_REMOTE` is not `true` on a laptop).

If the probe reports a blocked host, add it to the environment's allowed domains:
Go modules need `proxy.golang.org` and `sum.golang.org`, the docs build needs
`pypi.org` and `files.pythonhosted.org`, and `mise install` needs `dl.k8s.io` for `kubectl`, `get.helm.sh` for `helm` and
`releases.hashicorp.com` for `terraform`. `mise run lint-scripts` and `mise run test` download Terraform's
provider, which also needs `registry.terraform.io`.

## Bump a pinned tool

`mise run outdated` lists the tools that have a newer release. A weekly workflow keeps an
issue open with the same list.

1. Change the version in `mise.toml`.
2. Re-lock and install:

    ```bash
    mise lock
    mise install
    ```

3. Run `mise run check`, then commit `mise.toml`, `mise.lock` and anything under
   `.mise/locks/` together, as `build: bump <tool> to <version>`.

Bump `kubectl` with `kind`: it keeps the Kubernetes minor version of kind's node image.
`terraform` is also in the images of the GitLab pipeline's jobs:
[bump both](provide-resources-with-terraform.md#bump-terraform).

`locked = true` in `mise.toml` makes step 2 mandatory: `mise install` refuses a
version that `mise.lock` does not record, instead of installing an unverified file.

Three pins live outside `mise.toml` and move with it: the mise version itself
(`MISE_VERSION` and its two checksums in the session hook, `MISE_VERSION` in each
workflow that installs mise), the Ponytail tag (the session hook and `.claude/settings.json`), and the
documentation theme (`MKDOCS_MATERIAL` in `mise.toml`'s `[env]`). `mise run lint-scripts`
fails when the copies of the first two disagree.

`mise run outdated` also lists Argo CD, Crossplane, its provider for GitLab, GitLab, its
runner, PostgreSQL, the Alpine of the attachments' jobs, and the registry image of the cluster:
[bump them there](run-platform.md#bump-argo-cd-crossplane-or-gitlab). For Terraform's
Kubernetes provider, see [Bump the provider](provide-resources-with-terraform.md#bump-the-provider).

Backstage is pinned in `backstage/`: its release in `backstage.json`, every package in
`yarn.lock`. To bump it:

```bash
cd backstage
mise exec -- yarn backstage-cli versions:bump --release X.Y.Z
```

Then run `mise run check` and commit `backstage/`. `@playwright/test` has the version whose
Chromium is on the machine of a cloud session: bump it when that one changes.

## Add a Go dependency

```bash
go get example.com/module@vX.Y.Z
go mod tidy
```

Commit `go.mod` and `go.sum` with the code that needs the dependency. A new
runtime dependency needs an ADR ([ADR-0001](../explanation/decisions/0001-record-architecture-decisions.md)).
