---
title: Backstage integration
description: The settings of the catalog module, the entities and the annotations that it gives Backstage, what the card shows, what happens when a2p does not answer, and the limits.
audience: users
---

# Backstage integration

Two packages in [`backstage/plugins/`](../../backstage/plugins/) show the Capacities of a2p in a Backstage
([how to add them](../how-to/show-capacity-in-backstage.md)):

| Package | Is | Calls |
|---|---|---|
| `@chussenot/backstage-plugin-catalog-backend-module-a2p` | A module of Backstage's catalog, in the backend | `GET /catalog/v1/capacities` of the [Catalog API](catalog.md), every page, and nothing else |
| `@chussenot/backstage-plugin-a2p` | A plugin of the frontend with one card, for the new frontend system | The catalog of Backstage, and never a2p |

They are not published to npm. The release of Backstage that they are made and tested with is in
[`backstage.json`](../../backstage/backstage.json).

## Settings

In the configuration of the backend, under `a2p`:

| Setting | Value | Default |
|---|---|---|
| `baseUrl` | The `public_url` of the server, `https://host[:port]`. With `http` nothing is sent | None: the backend does not start without it |
| `tokenFile` | A file with the token of a [reader](../how-to/manage-readers.md) and nothing else. It is read at each run | None: the backend does not start without it |
| `schedule` | When a2p is read, as Backstage writes a schedule: `frequency` and `timeout`, both needed, and `initialDelay` | `{ frequency: { minutes: 1 }, timeout: { seconds: 30 } }` |

`timeout` is for a whole run, with all its pages. There is no setting for a token itself, and none that turns the verification of the
certificate off: `NODE_TLS_REJECT_UNAUTHORIZED` does not either. Another authority is given to Node, with `NODE_EXTRA_CA_CERTS`. A redirection
is not followed.

## Entities

Each run replaces all the entities of the module by what it read: a Capacity that left the catalog of a2p leaves Backstage.

| | A Capacity | An agent that owns one |
|---|---|---|
| `kind` | `Resource` | `Group` |
| `metadata.namespace` | `a2p` | `a2p` |
| `metadata.name` | Its id, as `redis.orders` | Its id, as `agt-0123456789abcdef0123456789abcdef` |
| `metadata.title` | None | None |
| `metadata.links` | Its merge request, titled `Merge request` | None |
| `spec.type` | Its kind, as `redis` | `agent` |
| `spec.owner` | The Group of its agent | |
| `spec.dependsOn` | For an attachment, its service and its namespace; else empty | |
| `spec.profile.displayName` | | The name of the agent, which Backstage shows in the place of the id |

A Resource is thus `resource:a2p/redis.orders`. The namespace `a2p` keeps them apart from the Resources of another source, which
can have the same names in `default`. Backstage adds the other side of each relation: `dependencyOf`, `ownerOf`. No entity has a relation to
a Component.

## Annotations

On a Resource. One without a value is absent.

| Annotation | Value |
|---|---|
| `a2p.chussenot.github.io/phase` | The [phase](capacity-api.md#phases) |
| `a2p.chussenot.github.io/reason` | Its reason |
| `a2p.chussenot.github.io/observed-at` | When a2p last observed it. Absent until the first time |
| `a2p.chussenot.github.io/provisioner` | `terraform`, `crossplane` or `argocd` |
| `a2p.chussenot.github.io/plan` | The plan, of a kind that has one |
| `a2p.chussenot.github.io/merge-request` | The address of its latest merge request. One that is not `http` or `https` is left out, here and in the links |
| `a2p.chussenot.github.io/on-main` | `true` or `false`: whether its file was on GitLab's `main` |
| `a2p.chussenot.github.io/host`, `…/port` | Of a [service](capacity-api.md#services): its address inside the cluster |
| `a2p.chussenot.github.io/secret-namespace`, `…/secret-name` | Of an [attachment](capacity-api.md#attachment): where its Secret is |
| `a2p.chussenot.github.io/secret-keys` | The keys of that Secret, with commas between them. Never a value: a2p has none to give |

Its other parameters, such as the limits of a namespace, are not in Backstage.

Every Resource and every Group also has `backstage.io/managed-by-location` and `backstage.io/managed-by-origin-location`:
`url:<baseUrl>/catalog/v1/capacities`.

On a Component, you write one yourself:

| Annotation | Value |
|---|---|
| `a2p.chussenot.github.io/namespace` | The name of a Capacity of the kind `namespace`, as `team-a`. The card then shows it. It changes nothing else |

## The card

It is titled "Capacity", in the overview of an entity, and its extension is `entity-card:a2p/capacity`. It has links, and nothing that requests,
changes or releases.

On a Resource of a2p, a row without a value is absent:

| Row | Shows |
|---|---|
| Kind, Plan, Owner, Provisioner | As above |
| Phase | [Below](#phase) |
| Address | `<host>:<port>` |
| Secret, Keys of the Secret | `<name> in the namespace <namespace>`, and the keys |
| Depends on, Used by | The ids of the others, as links, each with its phase |
| Merge request | Its address |

On a Component with the annotation:

| Row | Shows |
|---|---|
| Namespace | `namespace.<name>` with its phase |
| Attachments | Each attachment into that namespace with its phase, and under it its service with its own; `none` when there is none. Absent when the namespace was not found |

An id that Backstage does not have is text, not a link: `redis.orders (not found)`.

The card reads when the page is loaded. It does not read again and does not count further while the page stays open.

### Phase

`<phase> (<reason>), observed <age>`, with an icon:

```text
ready (observed), observed 1 min ago
ready (observed), stale, observed 10 min ago
unknown (not_observed), stale, never observed
```

| Icon | When |
|---|---|
| Warning, and the word `stale` | The phase is `unknown`, or the observation is more than three minutes old, or more than one minute in the future, or there is none |
| OK | `ready` |
| Error | `rejected`, `degraded`, `drifted`, `failed` |
| Pending | Every other phase |

Stale comes first: a `ready` that is too old is not shown as healthy. The age is by the clock of the browser, and the limits are fixed. With a `schedule`
slower than a minute or a clock that is wrong, Capacities that are well can look stale.

## When a reading fails

Every entity stays as it was, and the log of the backend has one error:

```text
The entities of a2p stay as they were: a2p answered 401
```

The next run tries again. After three minutes the card shows the phases as stale. A run fails as a whole, whichever page it fails at, when:

- the file of the token cannot be read;
- a2p does not answer before the `timeout`, or its certificate cannot be verified;
- it answers anything but 200, as 401 after the reader was revoked, or 503;
- its answer is not valid against [`catalog.json`](../catalog/v1/catalog.json), of which the module has a copy.

The token is in no entity and in no line of the log. An answer that is empty and valid is not a failure: it removes every entity.

a2p does not know whether a Backstage runs, and agents need none.

## The test application

`backstage/packages/` is the smallest application that loads both packages, for the tests of this repository. It is not a Backstage
to deploy: it keeps its catalog in memory, lets everyone in as a guest, and listens on `127.0.0.1` only.

## Limits

- **It can only read.** A Capacity is requested, changed and released by its agent, through the [Capacity API](capacity-api.md).
- **Whoever reads the catalog of Backstage sees every Capacity**: its name, its owner, its address or the name of its Secret. a2p sees one
  reader, and does not know the people behind it.
- **The annotation of a Component proves nothing.** Whoever writes the Component chooses the namespace; that a team owns it is not checked.
- **The namespace `a2p` is not reserved.** Whoever can register a file in the catalog of Backstage can put a Resource there on purpose, with the
  same annotations, and the card shows it like one of a2p. No annotation proves where it comes from, `managed-by-location` neither: the
  [Catalog API](catalog.md) says what exists.
- **It is not published.** You copy the code, and copy it again when the server is updated.
