---
title: Development harness
description: The mise tasks, the pinned tools, the CI workflows, the GitLab pipeline, the commit types and release tags, and the repository layout.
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
| `lint` | `go vet`, then `golangci-lint` ([`.golangci.yml`](../../.golangci.yml)); then `backstage-install`, and the types and the lint of [`backstage/`](../../backstage/) | `ci` |
| `backstage-install` | `yarn install --immutable` in `backstage/`: its dependencies, exactly as `yarn.lock` has them. `lint`, `test` and `mise run e2e backstage` run it; nothing else needs it | `ci` |
| `lint-scripts` | `shellcheck --severity=warning` on `scripts/*.sh`, `.claude/hooks/*.sh` and the `commit-msg` hook, then the self-tests of the hooks and scripts, [`platform_test.sh`](../../scripts/platform_test.sh): the manifests of `platform/` build, no container always pulls its image, every Application reads GitLab's `main`, but that of a2p itself, which reads `pipelines`, no commit can remove GitLab's volume, Crossplane packages are pinned and served from a service address, every GitLab group can be removed without waiting for GitLab, a cache of an agent has the memory it asked for and Argo CD's image, the admission policy of Applications fails closed and knows every directory of requests and every value of a chart, the Applications of two placements differ in the name only, `a2p serve` may only `get` the kinds it observes, `up` does not wait for what agents requested, `up` and `down` stop at each failure and `down` saves before it removes, and stops while a Capacity in AWS lives, [`placement_test.sh`](../../scripts/placement_test.sh): the charts for AWS make what the Terraform modules make, their jobs write down an end only of what this cluster had, a placement gives no more rights than its table says, and nothing of AWS is installed without one, [`terraform_test.sh`](../../scripts/terraform_test.sh): `terraform/` is formatted and valid, a file in `terraform/platform/capacity/` plans its three resources and a malformed one is refused, its versions are the same everywhere they are written, the image of `a2p-terraform` has the program, the root modules and the providers, a branch of a2p's account brings no code to a plan, and Terraform's namespaces have the label `down` finds them by, [`gitlab_test.sh`](../../scripts/gitlab_test.sh): the pipeline of `root/a2p` comes from the protected branch `pipelines`, the runner that applies is for protected branches only, `scripts/gitlab.sh push` keeps what was merged in GitLab, refuses to fill an empty GitLab with less than the cluster has, `missing` names that, never undoes a merge made meanwhile, and Argo CD's token is replaced without a gap or a trace, [`alerts_test.sh`](../../scripts/alerts_test.sh): each alert of `platform/alerts/` fires on what it is for and not otherwise, has a section in [the how-to](../how-to/answer-an-alert.md), and asks for metrics that a2p has, [`a2p_test.sh`](../../scripts/a2p_test.sh): `scripts/a2p.sh cluster` keeps the credentials that work, replaces the others and shows none, [`rollout_test.sh`](../../scripts/rollout_test.sh): a rollout changes the version of those it names and nothing else, and sends nothing that the platform does not list, and [`pins_test.sh`](../../scripts/pins_test.sh): the mise version, the Ponytail tag and the PostgreSQL image are the same everywhere they are written | `ci` |
| `test` | `go test -race` on every package, with a PostgreSQL in Docker ([`with-postgres.sh`](../../scripts/with-postgres.sh)), then [`ucp_test.sh`](../../scripts/ucp_test.sh): the profile and the answers of the server are valid against the official schemas of UCP and those of [`docs/ucp/`](../ucp/2026-12-24/capacity.json), and the answers of the [catalog](catalog.md), its errors included, against [`docs/catalog/v1/`](../catalog/v1/catalog.json), which refuses each of them with a member more, then [`database_test.sh`](../../scripts/database_test.sh): setup, backup and restore, also interrupted or with a damaged file; then `backstage-install`, the tests of `backstage/` and the build of its test application | `ci` |
| `openspec-check` | `openspec validate --all --strict` | `ci` |
| `build` | Builds `dist/a2p`, stamped with `git describe` | `ci` |
| `check-docs` | Front matter, Diátaxis sections, `nav` against the files ([`scripts/check-docs.sh`](../../scripts/check-docs.sh)) | `docs` |
| `docs-build` | Strict MkDocs build into `site/` | `docs` |
| `docs-serve` | Local preview with live reload | |
| `kind` | `mise run kind -- up \| load IMAGE... \| down`: the kind cluster ([`scripts/kind.sh`](../../scripts/kind.sh)) | |
| `platform` | `mise run platform -- up [--no-wait] \| status \| repair-gitlab \| load [DIRECTORY] \| down [--no-backup]`: Argo CD, Crossplane, GitLab, its groups and its runner in the kind cluster ([`scripts/platform.sh`](../../scripts/platform.sh)) | |
| `gitlab` | `mise run gitlab -- push [--accept-removal] \| project \| main \| missing \| backup FILE \| argocd [--if-needed] \| pipeline \| token \| secret \| groups \| url \| api PATH`: this repository in the cluster's GitLab, as the remote `gitlab`; `push` sends GitHub's `main` to it (`GITLAB_MAIN` names another commit, or a backup), and the [pipeline](#gitlab-pipeline) to its branch `pipelines`; `project` sets the settings, the runners and the schedule of `root/a2p` again; `main [BRANCH]` fetches its `main`, or another branch, and prints the commit, `missing` names the files that it lacks of what lives in the cluster, `backup` writes it to a file, `argocd` renews the token Argo CD reads it with, `pipeline` prints the last pipeline, its jobs and the end of their logs (`BRANCH=name` limits it to one branch), `secret` gives Crossplane's provider its token, `groups` lists GitLab's groups except those being removed, `api` calls GitLab's API with the administrator's token, and passes the options that follow to `curl` ([`scripts/gitlab.sh`](../../scripts/gitlab.sh)) | |
| `database` | `mise run database -- setup \| admin NAME \| create NAME \| drop NAME \| backup FILE \| fetch FILE [COPY] \| restore FILE`: a2p's PostgreSQL in the cluster ([how](../how-to/run-the-database.md), [`scripts/database.sh`](../../scripts/database.sh)); `A2P_DATABASE` names another database than `a2p` for `backup`, `fetch` and `restore`, and for the pods in `logins` | |
| `serve` | Builds a2p and runs `a2p serve` with `config.json` of `~/.config/a2p/serve/` or `$A2P_SERVE_DIR`, which [`scripts/a2p.sh setup`](../../scripts/a2p.sh) made ([how](../how-to/run-the-server.md)) | |
| `e2e` | [`e2e.sh`](../../scripts/e2e.sh) proves `a2p serve` on the kind cluster: `mise run e2e terraform`, `crossplane`, `argocd`, `gitops`, `agents`, `recovery`, `observe`, `attribution`, `catalog`, `backstage`, `redis`, `postgresql`, `mysql`, `rabbitmq`, `kafka`, `placements`, `operation`, `crossplane-aws-offline`, `crossplane-gcp-offline`, `clusters` or `upgrade`, or several; or `all`, in fifteen runs; or `rebuild` alone, which deletes the cluster first. It merges as the owner, in a project and a database of its own, and refuses to start while a Capacity exists. `A2P_FORMER` names another commit for `upgrade` to start from and go back to. With `A2P_E2E_GO_ON=1` a failed check or a wait in vain does not stop the run, which still fails at its end | |
| `resources` | Disk allowance and what uses it, memory, CPU, I/O, Docker ([`scripts/resources.py`](../../scripts/resources.py)) | |
| `trim` | Prints what would free disk; `mise run trim -- --apply` frees it ([`scripts/trim.sh`](../../scripts/trim.sh)) | |
| `outdated` | Lists what is pinned, in `mise.toml` or outside it, and has a newer release ([`scripts/outdated.sh`](../../scripts/outdated.sh)) | `tools` |
| `commits-check` | `cog check` on the commits since `origin/main` | `ci` (pull requests) |

## Pinned tools

The versions are in [`mise.toml`](../../mise.toml); the download URL and sha256 of
each, per platform, in [`mise.lock`](../../mise.lock). OpenSpec's npm dependency
tree is locked under `.mise/locks/`.

| Tool | Used for |
|---|---|
| Go | The language |
| golangci-lint | The `lint` task |
| Node | OpenSpec, the Ponytail plugin's hooks, and `backstage/` |
| Yarn (`aqua:yarnpkg/berry`) | The packages of `backstage/`, pinned in its `yarn.lock` |
| OpenSpec (`openspec`) | Specifications: `openspec/specs/`, `openspec/changes/` |
| beads (`bd`) | Work items: `.beads/` |
| pact | Multi-agent coordination: leases, messages, audit; its protocol is in `AGENTS.md` |
| recount | Audit: joins `.pact/events.jsonl` to agent session transcripts |
| Cocogitto (`cog`) | Conventional-commit check, version bump, `CHANGELOG.md` |
| shellcheck | The `lint-scripts` task |
| uv | Runs MkDocs with the pinned `mkdocs-material` (`MKDOCS_MATERIAL`), and `scripts/ucp_test.sh` with `jsonschema` and `openapi-spec-validator` (`JSONSCHEMA`, `OPENAPI_SPEC_VALIDATOR`) |
| kind | A Kubernetes cluster in a Docker container: [`scripts/kind.sh`](../../scripts/kind.sh) |
| kubectl | Talks to that cluster; same minor version as kind's node image. `scripts/platform.sh` puts it into the image of the attachments' jobs, whose tag has its version |
| terraform | Checks [`terraform/`](../../terraform/), runs in the tests of `cmd/a2p-terraform/`, and gathers the providers for the two images of the GitLab jobs, which have the same version |
| helm | Renders the charts of `platform/` in `scripts/platform_test.sh`; the version Argo CD has |
| promtool | Tests the alerts in `scripts/alerts_test.sh`. The archive of Prometheus has it. The server beside it runs in the scenario `operation` only |
| jq | Reads GitHub's JSON in the merge rule, [`scripts/automerge.sh`](../../scripts/automerge.sh), and its self-test |

Pinned outside `mise.toml`: mise itself (`MISE_VERSION` in
[`.claude/hooks/session-start.sh`](../../.claude/hooks/session-start.sh) and in each
workflow that installs mise), the Ponytail plugin (its marketplace tag in
[`.claude/settings.json`](../../.claude/settings.json) and in the session hook),
and what runs in the kind cluster: Argo CD (`platform/argocd/install.yaml`), Crossplane
(`platform/crossplane/Chart.yaml`), its providers for GitLab
(`platform/gitlab-provider/provider.yaml`) and AWS (`platform/aws-provider/provider.yaml`), GitLab (the image of
`platform/gitlab/gitlab.yaml`), its runner (`platform/gitlab-runner/deployment.yaml`), PostgreSQL
(`platform/a2p-database/postgresql.yaml`, and `scripts/with-postgres.sh` for the tests), the services of agents (`platform/<kind>/values.yaml`), Terraform's providers (`terraform/platform/versions.tf`, each root module in `terraform/modules/`, and `terraform/bootstrap/`), and next to the cluster
the package registry (`registry_image` in `scripts/platform.sh`).

## CI workflows

| Workflow | Runs on | Jobs |
|---|---|---|
| [`ci.yml`](../../.github/workflows/ci.yml) | pull requests, pushes to `main`, and on demand | `go`: fmt-check, lint, test, openspec-check, build, smoke test, binary as an artifact. `scripts`: lint-scripts. `commits`: `cog check` on the pull request's commits |
| [`docs.yml`](../../.github/workflows/docs.yml) | pull requests, pushes to `main`, and on demand | `build`: check-docs, strict build. `deploy`: GitHub Pages, from `main` only, skipped with a warning while Pages is not enabled |
| [`release.yml`](../../.github/workflows/release.yml) | tags `vX.Y.Z` and `vX.Y.Z-*` | `verify`: tag on `main`, changelog section exists. `build`: six targets, archives, `SHA256SUMS`. `publish`: provenance attestation (public repositories), GitHub release |
| [`automerge.yml`](../../.github/workflows/automerge.yml) | the end of `ci`, `docs` or `ready` on a pull request | `automerge`: [`scripts/automerge.sh`](../../scripts/automerge.sh) merges the pull request with a merge commit, deletes its branch and starts `ci` and `docs` on `main`, when it is not a draft, targets `main`, was opened by the owner from a branch of this repository, is not on an `improve/*` branch, is green on every workflow, and changes nothing in `.github/`, the rule or `.claude/settings.json` |
| [`ready.yml`](../../.github/workflows/ready.yml) | a pull request marked ready | `ready`: does nothing; its end starts `automerge.yml`, for a pull request whose checks were already green |
| [`tools.yml`](../../.github/workflows/tools.yml) | Mondays, and on demand | `outdated`: keeps one issue open that lists the pinned tools with a newer release, and closes it when there are none |

Actions are pinned to commit SHAs; Dependabot ([`.github/dependabot.yml`](../../.github/dependabot.yml))
proposes updates weekly. It does not read `mise.toml`: the `tools` workflow covers those pins.

## GitLab pipeline

The project `root/a2p` of the cluster's GitLab has two protected branches:

| Branch | Has |
|---|---|
| `main` | This repository, with the requests of agents. Its `.gitlab-ci.yml` has no effect by itself, nor has that of any other branch |
| `pipelines` | a2p in the cluster, [`platform/a2p-server/`](../how-to/run-a2p-in-the-cluster.md), and the pipeline of every branch, by the CI/CD setting of the project: [`.gitlab-ci.yml`](../../.gitlab-ci.yml) and [`templates/`](../../templates/) of the commit that `scripts/gitlab.sh push` sent, with the name of the image that it built |

The pipeline includes two templates:

- [`templates/a2p-terraform.yml`](../../templates/a2p-terraform.yml), for the placement `local`: [its jobs and inputs](a2p-terraform.md#jobs);
- [`templates/terraform.yml`](../../templates/terraform.yml), for `terraform/platform/`, below. Its jobs run only when the directory, the template or
  `.gitlab-ci.yml` changes, and in a pipeline that a person starts for `main`.

| Job | Runs on | Runs |
|---|---|---|
| `plan terraform/platform` | A merge request | `terraform fmt -check`, `init`, `validate`, `plan` |
| `apply terraform/platform` | The default branch, except on a schedule | `terraform init`, `apply -auto-approve`, one at a time |

| Input | Meaning | Default |
|---|---|---|
| `directory` | The Terraform root module, relative to the repository | None: required |
| `image` | The image of the jobs; without outbound network, it must carry the providers | HashiCorp's image, at the version of `mise.toml` |
| `plan_tags` | Tags of the runners that plan | `[]` |
| `apply_tags` | Tags of the runners that apply | `[]` |
| `data_only` | A regular expression for the accounts whose merge requests bring data only: their plan has the code of the default branch, and only `capacity/*.json` of the merge request. Here, a2p's account | `/^$/`: none |

The two runners belong to `root/a2p` and take the jobs of no other project:

| Runner, service account | Takes jobs of | Can |
|---|---|---|
| `terraform-plan` | Any branch | Read the cluster except Secrets, and the states |
| `terraform-apply` | Protected branches only | Read the same; write namespaces, quotas, limit ranges, the states and their locks |

| Item | Value |
|---|---|
| State of `terraform/platform/` | Secret `tfstate-default-platform`, namespace `terraform`, locked with a Lease |
| State of a Capacity | [One for each](a2p-terraform.md#place) |
| Image of the jobs of `terraform/platform/` | `a2p/terraform:<terraform>-kubernetes-<provider>`, from [`platform/terraform-image/Dockerfile`](../../platform/terraform-image/Dockerfile) |
| Image of the jobs of `a2p-terraform` | `a2p/a2p-terraform:<hash of its sources>`, from [`a2p-terraform.Dockerfile`](../../platform/terraform-image/a2p-terraform.Dockerfile). `.gitlab-ci.yml` says `unbuilt`, and `push` writes the tag |
| Rights of the runners | [`platform/gitlab-runner/`](../../platform/gitlab-runner/). Their tokens are in the Secret `gitlab-runner/runners` |
| Schedule | `refresh and finish`: each day at 03:17 UTC, on `main` |
| Settings of `root/a2p` | Merges make a merge commit, without squashing, with a message that has no title; nothing is merged without a pipeline that succeeded; no instance or group runner; nobody sets variables for a pipeline; no pipeline is canceled for a newer one; no pipelines of forks; nobody makes a tag; the subject of an identity token begins with the number of the project whose job runs, not with its path |

`scripts/gitlab.sh push` makes the project, the branches, the runners, the schedule and these settings.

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
| `SessionStart` | [`session-start.sh`](../../.claude/hooks/session-start.sh) | Provisions a cloud session, starts Docker and the resource sampler, trims the build cache; with `A2P_KIND=up` in the environment, also starts the kind cluster, and with `A2P_KIND=platform`, Argo CD in it, which starts Crossplane, GitLab, its groups and its runner without the session waiting for them; nothing elsewhere |
| `SessionStart` | `bd prime` | Loads the beads context, outside the cloud |
| `Stop` | [`agent-diagnosis.sh`](../../.claude/hooks/agent-diagnosis.sh) | Asks for the `agent-diagnosis` skill every 60 tool calls |
| `Stop` | `scripts/resources.py guard` | Asks Claude to free resources when less than 8 GB of disk or 1.5 GB of memory is left: once per session for each, and again only after it recovered |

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

## Session machine

A Claude Code cloud session runs on one machine, shared by every agent, build and
container. Measured on 24 December 2026; `mise run resources` gives today's figures.

| Resource | Figure | Consequence |
|---|---|---|
| Disk | About 57 GB to write in a new session. The filesystem is 252 GB, but the session has an allowance | `df`'s `Avail` is the figure. At 0, writes fail with `no space left on device` |
| Memory | 15.7 GB, no swap | When it runs out, the kernel kills a process |
| CPU | 4 cores | One cold Go build uses all four |
| cgroups | Version 1 | No per-agent limits; Kubernetes needs a setting to accept it |
| Docker | Installed, not started by the image | The session hook starts it |

What the work costs there (memory and disk are what the work adds; the session itself
holds about 0.7 GB of memory):

| Work | Time | Memory | Disk |
|---|---|---|---|
| Cold build of Go's standard library, alone | 16 to 20 s | 0.5 GB | 0.2 GB |
| The same in 3 agents at once | 48 to 53 s each | 1 GB | 0.5 GB |
| The same in 6 agents at once | 101 s each | 2 GB | 1.1 GB |
| A one-node kind cluster, at rest | 30 s to create | 0.6 GB | 2.5 GB with its image |
| That cluster with Argo CD and Crossplane | 45 s more | 2.3 GB in all | 6.6 GB in all |
| The same with GitLab | 70 s for its image, then 3 min for its first start | 5.6 GB in all | 17 GB in all |
| The same with Crossplane's GitLab provider and four groups | 1 min 22 s more | 6.7 GB in all; the provider 84 MB, the package registry 14 MB | Not measured |
| The same with the runner, the Terraform image and one apply | 1 min 6 s more | Not measured | Not measured |
| The cold build next to the cluster alone | 20 s | | |
| `backstage/`, on two cores, the first time | 78 s to install; 12 s more in `lint`, 29 s in `test` | Not measured | 1.5 GB, shared by the worktrees |
| The same again | 12 s in `lint`, 19 s in `test` | Not measured | 0.1 GB for each worktree |

The cluster alone, at rest, keeps a fifth of one core busy. Limiting each build to one
compiler (`-p=1`) did not make three parallel builds finish sooner.

[`scripts/resources.py`](../../scripts/resources.py):

| Command | Does |
|---|---|
| `scripts/resources.py` | Prints what is used now and what uses the disk (`mise run resources`) |
| `scripts/resources.py sample [--interval N]` | Appends one sample every `N` seconds (default 10) to `samples.jsonl`; a second sampler exits |
| `scripts/resources.py summary [--since T] [--until T]` | Prints the figures of a period as JSON; `null` without samples |
| `scripts/resources.py guard` | The `Stop` hook |

It reads `/proc`: outside Linux, `summary` prints `null` and the others do nothing. The
samples stay on the machine, in `$A2P_RESOURCES_DIR` (default
`/tmp/a2p-resources-<uid>`). A summary has:

| Key | Meaning |
|---|---|
| `samples` | Number of samples in the period |
| `mem_peak`, `mem_total` | Most memory in use, and the machine's, in bytes |
| `disk_min_avail`, `disk_written_net` | Least disk left, and how much the period filled, in bytes |
| `cpu_busy`, `cpu_busy_peak` | Share of the cores at work, mean and highest sample |
| `cores` | Number of cores |
| `cpu_tasks`, `cpu_tasks_peak` | Tasks running or waiting for a core, mean and highest sample |
| `cpu_over_secs` | Seconds with more than twice as many such tasks as cores |
| `io_wait`, `io_wait_peak`, `mem_wait_peak` | Share of the time some task was stalled on the disk (mean and highest sample), or on memory (highest) |
| `read`, `written` | Bytes read from and written to the disk |
| `worktrees_peak` | Most agent worktrees present at once |

[`scripts/trim.sh`](../../scripts/trim.sh) (`mise run trim -- <options>`) removes the Go
build cache entries unused for 120 minutes, and the worktrees that are unlocked, on a
branch merged into the shared branch, without uncommitted or untracked files, and
untouched for 6 hours. It always keeps the main checkout and the current worktree. When
no worktree ran `lint` or `test` for 120 minutes, it also removes the packages of
`backstage/`, from the cache (`~/.cache/a2p/yarn`) and from every worktree: the next run
installs them again.

| Option | Does |
|---|---|
| `--apply` | Removes; without it, `trim.sh` only prints what it would do |
| `--cache-only` | Leaves the worktrees and the packages of `backstage/` alone |
| `--hours N` | Keeps a worktree touched in the last `N` hours (default 6) |
| `--branch NAME` | The shared branch (default: the main checkout's) |

[`scripts/kind.yaml`](../../scripts/kind.yaml) holds the two settings without which no
cluster starts on this machine: the kubelet's `failCgroupV1: false`, because the
machine runs cgroup v1, and containerd's `restrict_oom_score_adj`, because a container
there may not lower its `oom_score_adj`. Both change nothing on a machine that needs
neither. A cluster's node has no outbound network.

`mise.toml` adds `-trimpath` to `GOFLAGS`, which lets worktrees share build cache
entries. A `go` run outside mise does not get the flag.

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
| `cmd/a2p-terraform/` | The [program](a2p-terraform.md) that runs Terraform for each Capacity in GitLab's jobs. It is not released: it is in their image |
| `cmd/a2p-renew/` | The job that [renews the token](../how-to/run-a2p-in-the-cluster.md#renew-the-credentials) of a2p in the cluster. It is not released: it is in the image of a2p there |
| `internal/` | The server's packages: `capacity`, `gitlab`, `kube`, `runplane` with a package for each module, `server`, `store`, `ucp`, `upstream` |
| `docs/` | This documentation, in four Diátaxis sections |
| `openspec/` | Specifications (`specs/`) and changes in progress (`changes/`) |
| `.beads/` | Issue tracker configuration and its committed export, `issues.jsonl` |
| `.pact/` | pact's event and message logs (committed) and its runtime state (ignored) |
| `.claude/` | Claude Code settings, the session hook, agents and skills |
| `.agents/skills/` | Agent skills shared by Claude Code and Codex (beads, OpenSpec) |
| `.codex/` | Codex hooks and configuration written by `bd init` |
| `platform/` | What runs in the kind cluster: Argo CD (`argocd/`), what it installs (`apps/`, `root.yaml`), the Crossplane chart (`crossplane/`), GitLab (`gitlab/`), Crossplane's provider for GitLab (`gitlab-provider/`), the GitLab groups (`gitlab-groups/`), GitLab's runner (`gitlab-runner/`), the two images of the Terraform jobs (`terraform-image/`), the image of the attachments' jobs (`attach-image/`), a2p itself (`a2p-server/`), its image (`a2p-image/`) and its database (`a2p-database/`), its alerts (`alerts/`), the identity of `a2p serve`, the admission policies and the Argo CD projects (`a2p/`), for a [placement in AWS](../how-to/make-with-crossplane-on-aws.md) Crossplane's providers (`aws-provider/`), what a placement has (`placement-aws/`) and the charts of a storage and of an access (`object-storage-aws/`, `access-aws/`), the charts of a cache, of a redis, of a postgresql, of a mysql, of a rabbitmq, of a kafka and of an attachment (`cache/`, `redis/`, `postgresql/`, `mysql/`, `rabbitmq/`, `kafka/`, `attachment/`), and the groups, caches, redis, postgresql, mysql, rabbitmq, kafka and attachments agents requested (`a2p-groups/`, `a2p-caches/`, `a2p-redis/`, `a2p-postgresql/`, `a2p-mysql/`, `a2p-rabbitmq/`, `a2p-kafka/`, `a2p-attachments/`) |
| `capacity/` | What agents requested from an [offering](cli.md#offerings), by module and placement: `argocd/local/`, `terraform/local/` (in GitLab only), and `argocd/local-b/` as an example. A placement in AWS has `crossplane-aws/NAME/`, or `terraform-aws/NAME/`, and one in Google Cloud the same with `gcp` |
| `terraform/` | `platform/`, a directory that GitLab CI applies, and `modules/`, the [root modules](a2p-terraform.md#root-module) of requested Capacities. `bootstrap/` is for the [administrator of an account](../how-to/prepare-an-aws-account.md), and no pipeline applies it |
| `backstage/` | The only TypeScript ([ADR-0015](../explanation/decisions/0015-go-server-typescript-plugin.md)): the entity provider and the card for Backstage (`plugins/`), and the application that tests them (`packages/`), which is not a Backstage to deploy |
| `templates/`, `.gitlab-ci.yml` | The GitLab CI templates for a Terraform directory and for `a2p-terraform`, and the pipeline that includes them |
| `scripts/` | The docs gate, the MkDocs hooks, the release-notes extractor, the resource tracker, the disk trim, the kind cluster and its platform, the push to its GitLab and the provider's token, what `a2p serve` needs to run, self-tests |
| `AGENTS.md`, `CLAUDE.md` | Agent instructions; the beads and pact blocks are tool-managed |
