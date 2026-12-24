---
title: Cut a release
description: Bump the version and write the changelog with Cocogitto, push the tag, and let the release workflow publish the binaries.
audience: maintainers
---

# Cut a release

Versions follow [Semantic Versioning](https://semver.org/) and are derived from the
[conventional commits](../reference/harness.md#commit-types) since the last tag.
Tags are `vX.Y.Z`.

## 1. Check you are ready

```bash
git switch main
git pull --ff-only
git status                 # clean
cog bump --auto --dry-run  # prints the next version, changes nothing
```

`--dry-run` finds nothing to bump when no commit since the last tag is a `feat`,
a `fix` or a breaking change.

## 2. Bump

```bash
cog bump --auto
```

Cocogitto runs every gate (`mise run check`), writes the new
section of `CHANGELOG.md`, commits it as `chore(version): vX.Y.Z` and creates the tag
`vX.Y.Z`. It pushes nothing. Read the new `CHANGELOG.md` section: it becomes the
release notes.

Before 1.0.0, a breaking change bumps the minor version. To choose the bump
yourself: `cog bump --minor` or `cog bump --patch`; add `--pre rc.1` for a
pre-release (`cog bump --minor --pre rc.1`).

## 3. Push

```bash
git push origin main
git push origin vX.Y.Z
```

If `main` is protected and refuses the first push, the version commit goes through a
pull request:

```bash
git push origin main:release/vX.Y.Z   # then open its pull request
# once it is merged:
git pull --ff-only
git push origin vX.Y.Z
```

GitHub merges that pull request by itself, with a merge commit, once its checks are
green ([what it leaves to you](../explanation/agent-workflow.md#why-a-ready-pull-request-is-merged-without-the-owner)).
If you merge it by hand, choose "Create a merge commit": a squash or a rebase leaves the
tag off `main`.

Push the tag on its own: GitHub starts no workflow for a push that creates more
than three tags at once.

## 4. Watch the release workflow

[`.github/workflows/release.yml`](../../.github/workflows/release.yml) then:

1. checks that the tagged commit is on `main`, and that `CHANGELOG.md` has a section
   for the tag;
2. cross-compiles for Linux, macOS and Windows on amd64 and arm64, with the tag as
   the version, and packages each binary with `README.md` and `CHANGELOG.md`;
3. checks that the Linux amd64 binary reports the tag;
4. attests build provenance (public repositories only);
5. creates the GitHub release with the archives, `SHA256SUMS` and the changelog
   section as notes. A tag with a `-` (`v1.2.0-rc.1`) is marked as a pre-release.

## If it fails

Nothing is published until the last step. If the failure was transient, re-run the
workflow from the Actions tab. If it needs a change, fix it on `main` and cut the
next patch version; the tag that failed simply has no release.

Never move or delete a tag that has a GitHub release: someone may have downloaded
it, and `go install ...@vX.Y.Z` caches it in the Go module proxy for good.
