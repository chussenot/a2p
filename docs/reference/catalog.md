---
title: Catalog API
description: The two operations through which a reader sees the Capacities of every agent and writes nothing - their fields, their pages and their refusals.
audience: users
---

# Catalog API

A reader, such as [Backstage](backstage.md), sees the living Capacities of every agent and can write nothing
([why](../explanation/decisions/0017-read-only-catalog-access.md)). The catalog is apart from the
[Capacity API](capacity-api.md): it takes no `UCP-Agent` header, its answers have no envelope, and
`GET /.well-known/ucp` does not name it.

The payloads are defined, with examples, by [`catalog.json`](../catalog/v1/catalog.json) and
[`rest.openapi.json`](../catalog/v1/rest.openapi.json). These allow no member that they do not name: a member more comes with a new
version, beside `v1`. Their addresses under `https://chussenot.github.io/a2p/catalog/v1/` answer only once GitHub Pages is enabled for this
repository.

## Every request

The endpoint is `<public_url>/catalog/v1`, on the server that the agents use.

| Header | Value |
|---|---|
| `Authorization` | `Bearer a2pr_…`, the token of a [reader](../how-to/manage-readers.md) |
| `Request-Id` | Optional: 1 to 128 letters, digits, `-`, `_` and `.`, returned and logged |

A reader's token is good for these two operations only: every other one refuses it like a token that does not exist. The catalog refuses an
agent's token in the same way.

## Operations

| Operation | Gives | Answer |
|---|---|---|
| `GET /catalog/v1/capacities` | The living Capacities of every agent, in [pages](#pages) | 200 `{"capacities": [...], "next": "<cursor>"}` |
| `GET /catalog/v1/kinds` | Every kind that is offered, whatever an agent may request: `name`, `description`, `provisioner`, and `attachable`, `true` or `false` | 200 `{"kinds": [...]}` |

A query parameter that is not named on this page is ignored: `?kind=redis` gives every kind. Of one that is given twice, the first value counts.

## Pages

| Parameter | Value |
|---|---|
| `limit` | The most Capacities of one page: 1 to 500, 100 when absent. Another value is refused, not rounded |
| `after` | The `next` of the page before |

Follow `next` until it is absent. A page can have fewer Capacities than `limit`, or none, and still have a next one.

The order is by kind, then by name, so an id is given once at most. A Capacity that changes meanwhile is given in its former or its new state.

## A Capacity

A Capacity is in the catalog from the acceptance of its creation until its end was observed. One that was `released`, or whose creation was
rejected, is not.

| Member | Value |
|---|---|
| `id`, `kind`, `name` | As in the [Capacity API](capacity-api.md#operations) |
| `owner` | The `id` and the `name` of the agent. The id never changes, the name can |
| `provisioner` | `terraform`, `crossplane` or `argocd` |
| `parameters`, `phase`, `reason` | What its owner reads in `2026-12-25` of the capability, whatever version that agent negotiates: the reason is `kubernetes_unavailable`, never `provider_unavailable` ([phases](capacity-api.md#phases)) |
| `observed_at` | When it was last observed. Absent until the first observation: the phase is then `unknown` and the reason `not_observed` |
| `on_main` | Whether its file was on GitLab's `main` at the last observation |
| `connection` | In the [form of `2026-12-25`](capacity-api.md#what-differs). For a [service](capacity-api.md#services), its address, `host` and `port`. For an [attachment](capacity-api.md#attachment), `secret`, with the namespace, the name and the keys. Absent for the other kinds, also for an `object-storage` and an `access`, whose connection has no such form |
| `depends_on` | The ids that its parameters name: for an attachment or an access its service, then its namespace. Else `[]` |
| `merge_request` | The address of the merge request of its latest request, whatever its state. Absent while there is none |

Two calls use the database at once; the others wait, 10 seconds at most, then get a 503.
An answer comes from the database alone. No call goes to GitLab or Kubernetes for a reader, so reading more often costs them nothing and shows
nothing new. When the last observation is older than 3 minutes, the phase is `unknown` with the reason `observation_stale`.

No answer has a value of a Secret, a token or an idempotency key.

## Errors

An object with `code` and `content`, which is for people.

| Status | Code | When |
|---|---|---|
| 400 | `invalid_request` | `limit` is out of range, or `after` is not the `next` of a page |
| 401 | `unauthorized`, with `WWW-Authenticate: Bearer` | There is no token, or it is not the valid one of a reader. This comes before the parameters are looked at |
| 404 | `not_found` | Another path under `/catalog/v1/`, whatever the token. That includes one with a `/` at its end or twice in a row: there is no redirect |
| 405 | `method_not_allowed`, with `Allow: GET` | Every method but `GET`, `HEAD` too, whatever the token |
| 500 | `internal_error` | The server failed. Its log says why |
| 503 | `unavailable` | The database did not answer. There is no `Retry-After`. Without a token, the answer is still 401 |

## What keeps it from writing

- The two paths have `GET` only.
- PostgreSQL holds the transaction of each request read-only, and refuses a statement that writes.
- Reading leaves no trace in the database: nothing there says when a token was last used. Each call has a line in the
  [log of the server](cli.md#logs), with the reader's name.
