# Design

## Layout

```
backstage/
  package.json, yarn.lock, tsconfig.json     the workspace, with every version pinned by the lock file
  plugins/catalog-backend-module-a2p/        the entity provider
  plugins/a2p/                               the frontend plugin
  packages/app/, packages/backend/           the smallest application that loads both
```

The application is made from the template of `@backstage/create-app` for the release of Backstage that `backstage/backstage.json`
records, in the new frontend system, which finds the plugin among the dependencies of the application. It is stripped of what the test does
not need: no TechDocs, no scaffolder, no search, no Kubernetes plugin. It uses the database in memory and the guest sign-in, and it is for
tests only: the documentation says that it is not a Backstage to deploy.

## The provider

It reads `GET /catalog/v1/capacities`, every page, with the reader's token, every minute by default, and replaces all its entities by
what it read. Its configuration:

```yaml
a2p:
  baseUrl: https://a2p.example.com
  tokenFile: /run/secrets/a2p-reader    # read at each run; never a token in the configuration
  # https only; the certificate is verified against Node's trust store, and no setting turns that off
  schedule: { frequency: { minutes: 1 }, timeout: { seconds: 30 } }
```

A failed reading, any answer but 200, or an answer that the schema of the catalog refuses, keeps the former entities and logs the error without the token.
An empty catalog that was read well removes them.

| a2p | Backstage |
|---|---|
| a Capacity `<kind>.<name>` | `Resource` named `<kind>.<name>` in the namespace `a2p`, `spec.type` the kind |
| its owner, an agent | `Group` named like the agent's id in the namespace `a2p`, `spec.type` `agent`, `spec.profile.displayName` the agent's name, and `spec.owner` of the Resource |
| what it depends on | `spec.dependsOn`, as references to the other Resources |
| phase, reason, time of observation, plan, provisioner, merge request, on `main` | annotations `a2p.chussenot.github.io/phase`, `reason`, `observed-at`, `plan`, `provisioner`, `merge-request`, `on-main` (`true` or `false`); the merge request also as a link, and only when its address is http or https |
| `connection` | annotations `host` and `port`, or `secret-namespace`, `secret-name` and `secret-keys`, the keys in one value with commas |

Each entity has the two location annotations of Backstage, with the address of the catalog, so that it is clear where it comes from.
The provider makes no relation to a Component.

The Resources are in a namespace of their own: in `default`, a run of the provider silently took over a Resource of another source that had the same name and no location key.
The card takes for a Capacity only a Resource in that namespace. Who can register a file in the catalog of Backstage can still put one there on purpose: the documentation says so.

## The plugin

One card, "Capacity", in two forms:

- On a Resource of a2p: kind, plan, phase with its reason and its age, owner, provisioner, where to connect or which Secret to read,
  what it depends on and what depends on it, and the link to the merge request. A phase `unknown` or older than three minutes is shown
  as stale, not as healthy. The three minutes are fixed and counted on the browser's clock: with a schedule slower than a minute, or a
  clock that is wrong, healthy Capacities look stale, which the documentation says. An observation more than a minute in the future is stale too.
- On a Component with the annotation `a2p.chussenot.github.io/namespace: <name>`: the Resource `namespace.<name>`, and the attachments
  that depend on it with their services. This is for display only: the annotation gives no right and creates nothing, and a name that no
  Capacity has is shown as "not found".

A dependency that Backstage does not have is shown by its id, as text, marked "not found". The card shows what the entity had when the
page was loaded and counts the age then; it does not read again by itself. The card reads the catalog of Backstage only. It has no button that changes something, and the plugin has no backend and no call to
a2p.

## Checks

`yarn tsc` and `yarn lint` of the workspace run inside `mise run lint`, `yarn test` and `yarn build` inside `mise run test`, so
`mise run check` and the CI run them without a change of `.github/`. Each of the two tasks first runs `yarn install --immutable` in
`backstage/`, which does nothing when the lock file is satisfied. `mise run build` stays the build of the Go binary: `mise run serve`
and `scripts/e2e.sh` depend on it, and neither needs Node. `scripts/e2e.sh` adds `backstage` to what it wants committed. Node is already pinned in `mise.toml`, for OpenSpec; Yarn is added. A test validates the samples of the provider
against `docs/catalog/v1/catalog.json`, so that a change of the catalog breaks the plugin's build and not its users.

The dependencies are 1.1 GB, and 0.4 GB more for the caches of Yarn and Jest. Yarn keeps one copy of each file, which every worktree links
to, in a directory of a2p's own (`~/.cache/a2p/yarn`), so another worktree costs 0.1 GB. Only removing every link frees them: `mise run
trim` removes the copy and the `node_modules` of every worktree together, once nobody used them for two hours. No package runs an install
script. The documentation of resources says what they cost.

## Proof

`scripts/e2e.sh backstage`, on the machine, with the server of the cluster's scenarios and the test application started from the
repository, which gets the certificate of that server with `NODE_EXTRA_CA_CERTS`. The scenario first runs `yarn install --immutable` in
`backstage/`; no scenario but this one needs Node:

1. The scenario makes a namespace, a redis and an attachment, and releases them at its end. The catalog of Backstage has a Resource
   for each, the attachment depends on the two others, and each is owned by the Group of its agent.
2. A Component with the annotation of the namespace is registered; the card of the test application, opened by `@playwright/test`, pinned in the lockfile of `backstage/`, in the
   Chromium that Playwright finds on the machine (the scenario fails with the command that installs it where there is none), shows the namespace, the attachment and the redis with their phases. A screenshot is kept with the report.
3. The redis is released after its attachment: within two refreshes, its Resource is gone.
4. The server is stopped: the entities stay, and the card shows them as stale after three minutes. It is started again before the end
   of the scenario, which releases what is left.
5. The reader's token is in no file of the repository, no log of Backstage and no entity.

Agents do not need any of it: the scenarios of the services run without Backstage.
