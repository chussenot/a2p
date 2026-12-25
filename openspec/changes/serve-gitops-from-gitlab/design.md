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
    alt GitLab's Deployment is missing or not available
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

The apply is also the way out when a bad commit breaks GitLab, which Argo CD cannot repair since it
reads the correction from there: `up` applies the checkout's files again when the Deployment is not
available. It does so in no other case, so Argo CD remains the only owner of a GitLab that works.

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

## Credential

- A project deploy token `argocd`, scope `read_repository`, 90 days. In `argocd/a2p-repository`, a Secret
  labelled `argocd.argoproj.io/secret-type: repository`, with `type`, `url`, `username`, `password`, and
  as annotations the token's id and its expiry. Applied server side, so that no annotation repeats it.
- `gitlab.sh argocd` makes a new one, replaces the Secret, asks Argo CD to refresh `platform`, waits until
  it compared after the change without an error, then deletes the older tokens of that name. When that
  fails, both tokens stay and the command exits with 1.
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
| GitLab built again, cluster kept | Its deploy tokens are gone, so Argo CD can read nothing and prunes nothing. `up` refuses to register the new project while requested resources live and its `main` lacks them, and says to send a backup |
| Two merge requests merged together | Argo CD compares the newer `main` and applies both |
| Bad commit breaks GitLab | `up` applies the checkout's files |

"Lacks them" is decided by names: each `a2p-cache-*` Application, each group in `a2p-groups` and each
namespace `a2p-ns-*` must have its file on the `main` to be registered.

## Migration

`up` on a platform of the former kind: sends `main`, registers the token, applies the root, which changes
every Application's source, then deletes the Service and the EndpointSlice `checkout`, stops the daemon
it finds by its base path, and removes the link. Cache files name the source of the chart. One written
before must be rewritten on GitLab's `main`; the upgrade notes give the `sed` command. None exists today.

## Security

Argo CD gains a token that reads one project, instead of an open port. `a2p serve` keeps its own token,
the administrator's is not used by Argo CD, and pushes to `main` stay with Maintainers.

## Tests

`scripts/gitlab_test.sh`: the three cases of `push` and the conflict, on local bare repositories.
`scripts/platform_test.sh`: every Application reads the GitLab address and `main`; the Secret of the test
template has no `last-applied`; no file names the daemon. End to end: `scripts/e2e.sh gitops` below.

## Documentation

ADR-0009, ADR-0002 partly superseded, `run-platform.md` (bootstrap, rotation, trying a commit, recovery),
`providing-resources.md`, `request-capacity.md`, `capacity-api.md`, `harness.md`, `CLAUDE.md`.
