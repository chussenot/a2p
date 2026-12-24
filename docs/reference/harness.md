---
title: Development harness
description: The mise tasks, the pinned tools, the CI workflows, the commit types and release tags, and the repository layout.
audience: contributors
---

# Development harness

## mise tasks

Run with `mise run <task>`. Defined in [`mise.toml`](../../mise.toml).

| Task | Does | In CI |
|---|---|---|
| `check` | Every gate below, serially | `ci`, `docs` |
| `fmt-check` | Fails if a Go file is not `gofmt`-clean | `ci` |
| `fmt` | Formats the Go code | |
| `lint` | `go vet`, then `golangci-lint` ([`.golangci.yml`](../../.golangci.yml)) | `ci` |
| `lint-scripts` | `shellcheck --severity=warning` on `scripts/*.sh`, `.claude/hooks/*.sh` and the `commit-msg` hook, then the self-tests of the hooks and scripts, and [`pins_test.sh`](../../scripts/pins_test.sh): the mise version and the Ponytail tag are the same everywhere they are written | `ci` |
| `test` | `go test -race` on every package | `ci` |
| `openspec-check` | `openspec validate --all --strict` | `ci` |
| `build` | Builds `dist/a2p`, stamped with `git describe` | `ci` |
| `check-docs` | Front matter, Diátaxis sections, `nav` against the files ([`scripts/check-docs.sh`](../../scripts/check-docs.sh)) | `docs` |
| `docs-build` | Strict MkDocs build into `site/` | `docs` |
| `docs-serve` | Local preview with live reload | |
| `outdated` | Lists the pinned tools that have a newer release ([`scripts/outdated.sh`](../../scripts/outdated.sh)) | `tools` |
| `commits-check` | `cog check` on the commits since `origin/main` | `ci` (pull requests) |

## Pinned tools

The versions are in [`mise.toml`](../../mise.toml); the download URL and sha256 of
each, per platform, in [`mise.lock`](../../mise.lock). OpenSpec's npm dependency
tree is locked under `.mise/locks/`.

| Tool | Used for |
|---|---|
| Go | The language |
| golangci-lint | The `lint` task |
| Node | OpenSpec, and the Ponytail plugin's hooks |
| OpenSpec (`openspec`) | Specifications: `openspec/specs/`, `openspec/changes/` |
| beads (`bd`) | Work items: `.beads/` |
| pact | Multi-agent coordination: leases, messages, audit; its protocol is in `AGENTS.md` |
| recount | Audit: joins `.pact/events.jsonl` to agent session transcripts |
| Cocogitto (`cog`) | Conventional-commit check, version bump, `CHANGELOG.md` |
| shellcheck | The `lint-scripts` task |
| uv | Runs MkDocs with the pinned `mkdocs-material` (`MKDOCS_MATERIAL`) |

Pinned outside `mise.toml`: mise itself (`MISE_VERSION` in
[`.claude/hooks/session-start.sh`](../../.claude/hooks/session-start.sh) and in each
workflow), and the Ponytail plugin (its marketplace tag in
[`.claude/settings.json`](../../.claude/settings.json) and in the session hook).

## CI workflows

| Workflow | Runs on | Jobs |
|---|---|---|
| [`ci.yml`](../../.github/workflows/ci.yml) | pull requests, pushes to `main` | `go`: fmt-check, lint, test, openspec-check, build, smoke test, binary as an artifact. `scripts`: shellcheck. `commits`: `cog check` on the pull request's commits |
| [`docs.yml`](../../.github/workflows/docs.yml) | pull requests, pushes to `main` | `build`: check-docs, strict build. `deploy`: GitHub Pages, from `main` only, skipped with a warning while Pages is not enabled |
| [`release.yml`](../../.github/workflows/release.yml) | tags `vX.Y.Z` and `vX.Y.Z-*` | `verify`: tag on `main`, changelog section exists. `build`: six targets, archives, `SHA256SUMS`. `publish`: provenance attestation (public repositories), GitHub release |
| [`tools.yml`](../../.github/workflows/tools.yml) | Mondays, and on demand | `outdated`: keeps one issue open that lists the pinned tools with a newer release, and closes it when there are none |

Actions are pinned to commit SHAs; Dependabot ([`.github/dependabot.yml`](../../.github/dependabot.yml))
proposes updates weekly. It does not read `mise.toml`: the `tools` workflow covers those pins.

## Git hooks

`.beads/hooks/` is the repository's hooks path, once `bd hooks install --beads` has set
it; without `--beads`, `commit-msg` does not run. bd manages its hooks there;
`commit-msg` is the project's own: it signs an agent's commit with a `Pact-Agent`
trailer, the name being the `PACT_AGENT` of [Worktrees](#worktrees), and refuses a
message `cog` cannot parse. Rebases keep the trailer a commit already has. Merges made
on GitHub do not run the hook.

## Claude Code hooks

Declared in [`.claude/settings.json`](../../.claude/settings.json).

| Event | Runs | Does |
|---|---|---|
| `SessionStart` | [`session-start.sh`](../../.claude/hooks/session-start.sh) | Provisions a cloud session; nothing elsewhere |
| `SessionStart` | `bd prime` | Loads the beads context, outside the cloud |
| `Stop` | [`agent-diagnosis.sh`](../../.claude/hooks/agent-diagnosis.sh) | Asks for the `agent-diagnosis` skill every 60 tool calls |

## Worktrees

| Item | Value |
|---|---|
| Location, branch | `.claude/worktrees/<name>` (ignored by git), `worktree-<name>`; `<name>` is `agent-<id>` for a subagent |
| Starts from | The current commit (`worktree.baseRef: head` in `.claude/settings.json`) |
| Shared with the main checkout | The pact state, the beads database, the git hooks |
| `PACT_AGENT` | `<name>`, unless already set. In the main checkout: `orchestrator` under Claude Code, nothing for a person |
| `BEADS_ACTOR` | `PACT_AGENT`, unless already set |
| `PACT_HARNESS_SUBAGENT` | `<id>`, for a subagent: the key recount finds its transcript with |

mise sets the three variables from [`scripts/agent-env.sh`](../../scripts/agent-env.sh),
for the tools run through its shims.

## Self-improvement

| Item | Value |
|---|---|
| Change proposed when | The same problem `key` is in 2 sessions or more (`RECURS`) |
| Change judged when | 3 sessions or more ran with it on `main` (`ENOUGH`) |
| Record of changes | [`.claude/improvements.json`](../../.claude/improvements.json): `key`, `problem`, `change`, `verdict` (empty until judged) |
| Branches | `improve/<key>`, `improve/<key>-verdict` |

The thresholds are in [`scripts/agent_report.py`](../../scripts/agent_report.py).

## Commit types

Commits follow [Conventional Commits](https://www.conventionalcommits.org/):
`type(scope): description`. CI rejects a pull request containing a commit that
Cocogitto cannot parse.

| Type | For | Bumps | Changelog section |
|---|---|---|---|
| `feat` | A user-visible capability | minor | Features |
| `fix` | A bug fix | patch | Bug Fixes |
| `perf` | A performance improvement | none | Performance Improvements |
| `refactor` | Code change without behaviour change | none | Refactoring |
| `test` | Tests only | none | Tests |
| `docs` | Documentation only | none | Documentation |
| `build` | Build system, toolchain, dependencies | none | Build system |
| `ci` | Workflows | none | Continuous Integration |
| `chore` | Anything else, including `chore(version)` from `cog bump` | none | Miscellaneous Chores |
| `style` | Formatting only | none | Style |
| `revert` | Reverting a commit | none | Revert |

A `!` after the type (`feat!:`) or a `BREAKING CHANGE:` footer bumps the major
version; before 1.0.0, Cocogitto bumps the minor version instead.

## Release tags and artifacts

| Item | Format |
|---|---|
| Tag | `vX.Y.Z`, or `vX.Y.Z-<pre>` for a pre-release (`tag_prefix` in [`cog.toml`](../../cog.toml)) |
| Archive | `a2p_X.Y.Z_<os>_<arch>.tar.gz`; `.zip` for Windows |
| Targets | `linux`, `darwin`, `windows` × `amd64`, `arm64` |
| Checksums | `SHA256SUMS`, one line per archive |
| Notes | The tag's section of [`CHANGELOG.md`](../../CHANGELOG.md) |

## Repository layout

| Path | Contains |
|---|---|
| `cmd/a2p/` | The binary's entry point |
| `docs/` | This documentation, in four Diátaxis sections |
| `openspec/` | Specifications (`specs/`) and changes in progress (`changes/`) |
| `.beads/` | Issue tracker configuration and its committed export, `issues.jsonl` |
| `.pact/` | pact's event and message logs (committed) and its runtime state (ignored) |
| `.claude/` | Claude Code settings, the session hook, agents and skills |
| `.agents/skills/` | Agent skills shared by Claude Code and Codex (beads, OpenSpec) |
| `.codex/` | Codex hooks and configuration written by `bd init` |
| `scripts/` | The docs gate, the MkDocs hooks, the release-notes extractor, self-tests |
| `AGENTS.md`, `CLAUDE.md` | Agent instructions; the beads and pact blocks are tool-managed |
