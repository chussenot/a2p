---
title: Configure the GitHub repository
description: The GitHub settings that only the repository's owner can change, what each one gives, and how to check it.
audience: maintainers
---

# Configure the GitHub repository

These settings are not in git, and an agent's session is refused them: the owner changes
them once, in **Settings** of the repository. None is done yet, and nothing stops working
without them. The first matters most.

## 1. Protect `main`

Without it, a direct push to `main` skips every check.

**Settings → Branches**, add a protection rule for `main`:

| Option | Value |
|---|---|
| Require a pull request before merging | On, with no approval required: `automerge.yml` cannot give one |
| Require status checks to pass | On, with the four checks below |
| Require branches to be up to date | Off: `automerge.yml` does not update a branch, so it could not merge one that is behind |
| Do not allow bypassing the above settings | Off: [a release](release.md) pushes its version commit to `main` |

The checks, by their exact names:

- `format, lint, test, build`
- `shellcheck`
- `conventional commits`
- `build`

**Check it:** the next pull request lists the four as required, and is still merged by
itself once they are green. That merge under a protected `main` has not been tested yet.

## 2. Publish the documentation

**Settings → Pages → Build and deployment → Source: GitHub Actions.** Then run the `docs`
workflow once from the **Actions** tab. The site is public
([more](write-documentation.md#publishing)).

**Check it:** <https://chussenot.github.io/a2p/> answers.

## 3. Delete the branch `improve/probe`

It is left from a test and has nothing to keep. Delete it on the **Branches** page, or:

```bash
git push origin --delete improve/probe
```

## Optional: GitHub's own auto-merge

With `main` protected, **Settings → General → Allow auto-merge** would let GitHub do part of
what [`automerge.yml`](../../.github/workflows/automerge.yml) does. Keep the workflow: it
also holds back the pull requests
[only the owner merges](../explanation/agent-workflow.md#why-a-ready-pull-request-is-merged-without-the-owner).
