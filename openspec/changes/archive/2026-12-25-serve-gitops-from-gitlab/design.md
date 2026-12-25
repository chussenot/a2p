# Design

Measured on 2026-12-25 on the platform (GitLab 19.7.0, Argo CD 3.6.7), from the repo-server:

| Question | Answer |
|---|---|
| Does `http://gitlab.gitlab.svc/root/a2p.git` answer? | Yes. Without a credential: `could not read Username`. First sync in 2 s |
| What can a deploy token with `read_repository` do? | Fetch. A push is answered 403, the API 404 |
| How long until a merge is seen? | 2 s and 45 s in two trials; at most two periods of 30 s |
| What does a revoked token look like? | `Synced`, with the old revision, for about 3 minutes (Argo CD's grace period for repository errors), then an error |
| A new token in the same Secret? | Working again after 29 s, without a restart |

## Bootstrap

```mermaid
sequenceDiagram
    participant U as platform.sh up
    participant K as cluster
    participant G as GitLab
    participant A as Argo CD
    U->>K: kubectl apply platform/argocd (from the checkout)
    alt GitLab's Deployment or volume does not exist
        U->>K: kubectl apply platform/gitlab (from the checkout)
    end
    U->>G: wait, then gitlab.sh push: project root/a2p, main
    U->>G: gitlab.sh argocd: deploy token, read_repository
    U->>K: Secret argocd/a2p-repository
    U->>K: kubectl apply platform/root.yaml
    A->>G: fetch main
    A->>K: adopts GitLab, installs the rest
```

Options, best first:

1. **`kubectl apply` of `platform/gitlab`, then Argo CD (chosen).** Argo CD itself is installed this
   way already. The files are the same, so Argo CD finds its own manifests and adopts them. No local
   source ever exists, so none can stay by mistake.
2. A bootstrap Application that reads a local source, then a second root. It needs the daemon for the
   first minutes of each cluster, two roots, and a moment when GitLab passes from one to the other.
3. GitLab outside Argo CD for good. Simple, but its version would no longer follow git.

`kubectl apply` (client side, as Argo CD does) leaves the same `last-applied` annotation, so that the
adoption changes nothing and the pod does not restart: a proof of the tasks.

When both exist, `up` only waits: after a restart of the machine GitLab needs minutes, and another
image than the one Argo CD wants would migrate the volume and then be put back.

**When a commit breaks GitLab**, Argo CD cannot repair it, since it reads the correction from there, and would undo a repair by
hand. `scripts/platform.sh repair-gitlab` stops Argo CD's application controller, applies the checkout's `platform/gitlab` and waits for
GitLab's API. Then it compares `platform/gitlab` on GitLab's `main` with the checkout: when they are the same the controller
starts again; otherwise it stays stopped, and the command says to send the correction with `gitlab.sh push` and to be run again. An annotation on the controller says who
stopped it; `up`, which would start it again, refuses while it is there and names the command. `status` says it too.

`up --no-wait` installs Argo CD and leaves all the rest, in the same order, to a background process with the log
`~/.local/state/a2p/platform.log`. A failure ends the log with one line that starts with `platform:`, and `status` shows it.

## GitHub, GitLab and the way between

GitLab's `main` is what is provisioned: GitHub's `main` plus the accepted requests. Changes go one way.
`gitlab.sh push` then has three cases, without touching a work tree:

- GitLab's `main` is an ancestor of the commit to send: fast-forward.
- The commit is already in GitLab's `main`: nothing to do.
- Otherwise `git merge-tree --write-tree` and `git commit-tree` make a merge commit whose first
  parent is GitLab's `main`. A conflict sends nothing and names the files. If `main` moved meanwhile,
  GitLab refuses the push, and the command is run again.

`pull` disappears: what agents requested belongs to this cluster, not to the public repository.
`backup FILE` writes GitLab's `main` as a git bundle, which `GITLAB_MAIN` can send to a new GitLab.

- **Images first.** A node cannot pull. Before `main` moves, `push` loads the images that the manifests of the commit to
  be sent name (`scripts/platform.sh images` on that commit), the Terraform image and the Crossplane packages it pins, or a new version of GitLab would stop the only source.
- **Trying a commit** that GitHub does not have, with `GITLAB_MAIN=HEAD`, puts it on the platform for good. The command says so, and that a commit
  that reverts it is the way back, like any other change. An agent's request stays apart from it.
- **Filling an empty GitLab** is where requests can be lost, so that is where they are protected: before the first commit is
  sent to a project without `main`, `push` compares it with the cluster and refuses when a requested resource has no file there (below). A
  refusal leaves the project empty: no pipeline runs, and Argo CD has nothing to compare with. It prints each path that is missing. The way on is a commit with those files
  on top of the backup (what they hold is in the cluster's objects and, later, in the registry), or `--accept-removal`, which says what will be destroyed.

## Credential

- A project deploy token `argocd`, scope `read_repository`, 90 days. In `argocd/a2p-repository`, a Secret
  labelled `argocd.argoproj.io/secret-type: repository`, with `type`, `url`, `username`, `password`, and
  as annotations the token's id and its expiry. Applied server side, so that no annotation repeats it.
- `gitlab.sh argocd` makes a new one and reads `main` with it from Argo CD's repository server, before anything is replaced: that Argo CD
  "compared without an error" proves nothing, since it hides a failed fetch for 3 minutes. When that fails, the new token is deleted and the command exits
  with 1; the Secret was not touched. Otherwise it replaces the Secret, then deletes the older tokens of that name.
- `up` runs it when the Secret is missing, its token is not active in GitLab, or it ends within 30 days.
  `status` shows the expiry, and any Application whose comparison is older than 5 minutes: the
  defect that Argo CD itself hides for 3 minutes.
- The token travels from `curl` to `kubectl` through pipes, never as an argument.

HTTP is enough: both ends are pods of one node, the token can only read, and the runner and Crossplane
use the same address. Elsewhere, the URL becomes `https` and the authority goes to
`argocd-tls-certs-cm`. TLS verification is never turned off.

## Polling, not a webhook

A webhook would save at most a minute per merge. It needs GitLab to be allowed to call the local network, a
shared secret, and polling anyway for what it misses. `timeout.reconciliation` stays 30 s. Eight
`ls-remote` per period is what GitLab serves.

## Failure and recovery

| Case | Behaviour |
|---|---|
| GitLab down | Nothing changes in the cluster. Argo CD reports the error after its grace period and goes on by itself when GitLab returns |
| Token revoked or expired | The same, until `gitlab.sh argocd` |
| Machine or cluster restarted | Pods come back; no process of the machine is needed |
| GitLab built again, cluster kept | Its deploy tokens are gone, so Argo CD can read nothing and prunes nothing. `push`, also within `up`, refuses to fill it with a commit that lacks a requested resource that lives, and says to send the backup |
| The same, for groups and runners | Crossplane finds each by GitLab's number for it, which another GitLab gives to something else. The provider's Secret says which GitLab its token is for; before it gets the token of another one, or when it does not say, the numbers are removed from every object that was made before this GitLab was installed: its name, its status, then its parent's, which the provider reads again from the first two. The runner's pod reads its new tokens by itself |
| Two merge requests merged together | Argo CD compares the newer `main` and applies both |
| Bad commit breaks GitLab | `repair-gitlab`, see above |
| GitLab's Application removed by a commit | The namespace and the volume stay: both have `Prune=false,Delete=false` |

"Lacks them" is decided by names: each `a2p-cache-*` Application, each group in `a2p-groups` and each
namespace `a2p-ns-*` must have its file in the commit to be sent.

`down` first saves GitLab's `main` to `~/.local/state/a2p/` with `backup`, and stops when it cannot, unless `--no-backup` is given. It then deletes
the namespace itself, since Argo CD may not.

## Migration

`up` on a platform of the former kind: sends `main`, registers the token, applies the root, which changes
every Application's source. Once every Application in the cluster names GitLab, it deletes the Service and the EndpointSlice
`checkout`, stops the daemon it finds by its base path, and removes the link. `push` refuses a commit whose
`platform/root.yaml` does not read GitLab, as an `origin/main` older than this change does. Cache files name the source of the chart. One written
before must be rewritten on GitLab's `main`; the upgrade notes give the `sed` command. None exists today.

## Security

Argo CD gains a token that reads one project, instead of an open port. `a2p serve` keeps its own token,
the administrator's is not used by Argo CD, and pushes to `main` stay with Maintainers.

## Tests

`scripts/gitlab_test.sh`: the three cases of `push`, the conflict and the refusal to fill, on local bare repositories.
`scripts/platform_test.sh`: every Application reads the GitLab address and `main`; the Secret of the test
template has no `last-applied`; `up` and `down` run against stand-ins, with each failure of theirs. End to end: `scripts/e2e.sh gitops` below.

## Documentation

ADR-0009, ADR-0002 partly superseded, `run-platform.md` (bootstrap, rotation, trying a commit, recovery),
`providing-resources.md`, `request-capacity.md`, `capacity-api.md`, `harness.md`, `CLAUDE.md`.
