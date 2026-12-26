---
title: Show Capacity in Backstage
description: Add a2p's catalog module and card to a Backstage that you run, give them a reader's token, name a namespace on a Component, and find out why nothing appears.
audience: users
---

# Show Capacity in Backstage

You run a Backstage, and an a2p server that it can reach over https. This adds two packages to that Backstage: a module of its backend,
which reads the [catalog](../reference/catalog.md) of a2p, and a plugin of its frontend, which has one card. Neither can request, change
or release a Capacity. What they show, field by field, is in [Backstage integration](../reference/backstage.md).

Your Backstage needs:

- the release in [`backstage.json`](../../backstage/backstage.json), or one that has the same packages. An older one was not tried;
- the new frontend system, whose `createApp` comes from `@backstage/frontend-defaults`. In an app of the former system the module works, but
  there is no card.

## Get the code

The packages are not published to npm. They are source code in the repository of a2p, and you copy them into yours. Take the commit that
your server was built from: the module refuses an answer that its own copy of the catalog's schema does not allow. In the root of your
Backstage, with `../a2p` a clone of a2p at that commit:

```bash
cp -r ../a2p/backstage/plugins/{a2p,catalog-backend-module-a2p} plugins/
rm -f plugins/a2p/src/*.test.tsx plugins/catalog-backend-module-a2p/src/*.test.ts
yarn workspace backend add '@chussenot/backstage-plugin-catalog-backend-module-a2p@workspace:^'
yarn workspace app add '@chussenot/backstage-plugin-a2p@workspace:^'
```

The tests stay behind because one of them reads a file of a2p's repository. Leave the rest of `backstage/`: its `packages/` are a
[test application](../reference/backstage.md#the-test-application), not a Backstage to deploy.

## Add the module and the plugin

1. In `packages/backend/src/index.ts`, before `backend.start()`:

   ```ts
   backend.add(import('@chussenot/backstage-plugin-catalog-backend-module-a2p'));
   ```

2. If `app-config.yaml` has `app.packages: all`, as a new Backstage does, the app finds the plugin by itself. If not, add it in
   `packages/app/src/App.tsx`:

   ```ts
   import a2pPlugin from '@chussenot/backstage-plugin-a2p';

   export default createApp({
     features: [a2pPlugin], // beside yours
   });
   ```

## Give it the token and the address

1. Get the token of a reader, from whoever administers a2p: [Give Backstage its token](manage-readers.md#give-backstage-its-token). An agent's
   token does not work.

2. Put it alone in a file that only the backend of Backstage can read. It belongs in no configuration, no image and no page.

3. Add the settings to the configuration of that backend. Without them the backend does not start:

   ```yaml
   a2p:
     baseUrl: https://a2p.example.com
     tokenFile: /run/secrets/a2p-reader
   ```

   `baseUrl` is the `public_url` of the server, without a path. Only https works, and no setting turns the verification of the certificate
   off. The module reads every minute; [`schedule`](../reference/backstage.md#settings) changes that.

4. If the certificate of a2p is not from an authority that Node knows, as the self-signed one that `scripts/a2p.sh setup` makes, name it, or
   its authority, in the environment of the backend. Node reads the file when it starts:

   ```bash
   export NODE_EXTRA_CA_CERTS=/etc/backstage/a2p.crt
   ```

   The certificate must be for the host in `baseUrl`. The one of `setup` is for `127.0.0.1` and `localhost` only: a Backstage on another
   machine needs a server that [listens](../reference/cli.md#configuration-of-serve) there, with a certificate for its name.

5. Restart the backend, and build or start the app again.

## Look at the result

In the catalog of Backstage, choose the kind Resource: there is one for each living Capacity, such as `redis.orders`, owned by the agent that
requested it. They are in the Backstage namespace `a2p`, so the page of that one ends in `/a2p/resource/redis.orders`. It has the card
"Capacity" in its overview.

In a new Backstage, the card comes after all the others. To have it first, name it in the configuration of the app:

```yaml
app:
  extensions:
    - entity-card:a2p/capacity
```

## Show the Capacity of an application

Put the name of a namespace of a2p on the Component, without `namespace.` before it:

```yaml
apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: orders
  annotations:
    a2p.chussenot.github.io/namespace: team-a
spec:
  type: service
  lifecycle: production
  owner: team-a
```

Its card then has the namespace, each attachment into it, and the service of each attachment. The annotation is for display only. It gives
no right and creates nothing, and nobody checks it: that a Component names a namespace does not prove that its team owns it.

## Replace the token

1. Have the token [replaced with an overlap](manage-readers.md#replace-the-token), so that the former one still works meanwhile.
2. Write the new one into the file. The module reads the file at each run: no restart.
3. After the next run, look for `a2p answered 401` in the log of the backend. If it is not there, the new token works.

## When it does not work

The log of the backend has the reason: search it for `The entities of a2p stay as they were`. A reading that succeeds logs nothing.

| The log or the page has | Do |
|---|---|
| `Missing required config value at 'a2p'`, and the backend stops | Add the [settings](#give-it-the-token-and-the-address) to a file that this backend loads |
| `ENOENT: no such file or directory` | Correct `tokenFile`, or put the file there |
| `a2p answered 401` | The token is not the valid one of a reader: revoked, replaced, an agent's, or not whole |
| `a2p answered 503` | The server has no database, or too many readers call at once. The next run tries again |
| `Protocol "http:" not supported` | Use https in `baseUrl` |
| `self-signed certificate`, or another refusal of the certificate | Set `NODE_EXTRA_CA_CERTS` for the process of the backend, and restart it |
| `Hostname/IP does not match certificate's altnames` | Use a host that is in the certificate, or make a certificate for this one |
| `ECONNREFUSED` | The server does not run or does not listen there. Try [`/readyz`](run-the-server.md#start-it-and-check-it) from the machine of the backend |
| `the answer of a2p is not valid` | The packages and the server are from different commits: [update them](#update-the-packages) |
| No such line, and no Resource | Is the module in `packages/backend/src/index.ts`? Then the log has `Registered scheduled task: a2p-refresh`. Has a2p a living Capacity? |
| Resources, but no card | Is the plugin a dependency of `packages/app`, and found by `app.packages` or in `features`? Was the app built again? |
| `(not found)` beside an id | a2p has no such living Capacity, or Backstage has not read it yet |
| `stale` everywhere | The readings fail, the `schedule` is too slow, or the clock of the browser is wrong: [when it is stale](../reference/backstage.md#phase) |

## Update the packages

After an update of the server, take its commit in the clone of a2p, then replace the two directories:

```bash
rm -rf plugins/a2p plugins/catalog-backend-module-a2p
cp -r ../a2p/backstage/plugins/{a2p,catalog-backend-module-a2p} plugins/
rm -f plugins/a2p/src/*.test.tsx plugins/catalog-backend-module-a2p/src/*.test.ts
yarn install
```
