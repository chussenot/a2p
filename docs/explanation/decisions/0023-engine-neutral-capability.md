---
title: "ADR-0023: The next version of the capability names no engine, and later kinds need no version of their own"
description: What the version 2027-01-01 of the capability drops and adds, why its connection has one open form, and when a further version is still needed.
audience: contributors
---

# ADR-0023: The next version of the capability names no engine, and later kinds need no version of their own

Status: Accepted. Extends [ADR-0016](0016-capability-versions.md).

## Context

Both released versions of the capability require `provisioner` with one of three names, a source for each condition and a list of Kubernetes objects. An agent can do nothing with them, and with several modules for one kind they are wrong more
often than right: a bucket is no Kubernetes object. A connection is one of two closed forms, so every kind that connects in another way needs a version, with schemas, samples and a third, a fourth, a fifth set of tests.

## Decision

- **`2027-01-01`** drops `provisioner`, `resources`, the `source` of a condition and of an event, and what names an engine from the history: an execution is an id with its begin and end. The reason `kubernetes_unavailable` is `provider_unavailable`, `gitlab_refused` is `change_refused`. The message of a condition says for people what is wrong and may name a system.
- **A plan is described**: for each value of `plan` that the agent may use, a description, and where its data is: region and residency, when they are part of what is promised.
- **`connects_by`** replaces `attachable`: `attachment` for a credential in a Secret, `access` for the identity of a workload.
- **One form for a connection**: `interface`, a word such as `postgresql` or `s3`; `attributes`, a map of names to strings and numbers; and for an attachment `secret`. The description of the kind says which attributes there are.
- **A kind belongs to the first version whose forms can say it.** So a kind that is added later belongs to `2027-01-01` and appears there: its schemas have always said that kinds and interfaces are open lists.
- **The former versions are served as they are**, with every member they have.

## Alternatives not kept

- **`provisioner: "managed"`.** The schemas list three values. A former client would refuse it.
- **A closed form per interface.** Precise, and a version for each kind.
- **A JSON Schema per kind, served by the server.** An agent would need a validator at run time to read a host name.
- **No new version, only new values.** Then AWS would be `provisioner: "crossplane"` for ever, and an engine could not be changed without a client seeing it.

## Consequences

- A program that wants a certain attribute has to look for it, and a missing one is a fault of a2p that no schema finds. A test per kind compares the attributes with the description.
- Three versions are served. The oldest can be dropped by an ADR, once the registry says that no agent negotiated it for a while.
- A new kind of thing, as opposed to a new kind, still needs a version: another condition, another operation.
