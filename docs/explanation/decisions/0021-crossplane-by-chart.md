---
title: "ADR-0021: A Capacity made by Crossplane is a chart of managed resources that Argo CD delivers"
description: Why a2p uses no Composition, how a placement becomes a namespace with its own provider configuration, and which facts say that a cloud resource exists or is gone.
audience: contributors
---

# ADR-0021: A Capacity made by Crossplane is a chart of managed resources that Argo CD delivers

Status: Accepted, not yet proven on a real account.

## Context

Crossplane 2 offers composite resources and functions to make one object out of many. a2p has charts that Argo CD installs, one Application per Capacity, for its services, and a proven way to
observe, change and release them. A bucket needs about six managed resources.

## Decision

- **An Application per Capacity, of a chart that holds managed resources.** The file, the parent Application, the delivery and the release are those of the services.
- **The module reads the managed resources**, by the names the chart gives them: `Synced`, `Ready`, the reason when they are not, and what the provider last read in the cloud, which must be what the file means. It does not rely on Argo CD's health, which looks at the first two only.
- **`released` needs the managed resources gone.** They keep a finalizer until the cloud has deleted what they stand for, so the Application's end is theirs.
- **A namespace per placement**, with one namespaced `ProviderConfig` in it, written by the platform. No cluster-wide configuration, no default one: a resource that names none fails.
- **An `AppProject` per placement** limits what a requested file can install to the listed kinds in that namespace.
- **Admission makes a requested file data.** An Application could name any chart and revision. A policy that fails closed lets a requested one name only the repository, the chart, the revision and the project that the platform allows, and the values that the chart lists. Images are constants of the chart, because its jobs check who owns what.
- **Settings of a bucket are not deleted, they end with it.** Their objects have no `Delete` in their management policies, so that a bucket that S3 refuses to delete stays private, encrypted and with its expiry.
- **The end is written down.** A job writes into the cluster that it had all managed resources, and another one, after they are gone, that they ended. Only then a2p says `released`. That nothing is there is no proof: a cluster that was built again has nothing either.
- **A cluster serves one environment.** One provider process can take the role of each of its placements, so production is not beside the rest.
- **Only the packages and definitions that are used** are installed and activated, with fixed versions.

## Alternatives not kept

- **A composite resource with a Composition.** It would be a second templating language, a second place where a default can hide, and it is deleted before its cloud resources are, unless an alpha feature is on that Argo CD's way of deleting
  turns off. It becomes right when one resource needs a value that another one only has after it exists, and references do not cover it.
- **a2p creating the objects itself.** A third write and a permanent right in the cluster.
- **Crossplane for databases.** Possible, and not recommended: [the matrix](../run-plane/clouds.md#terraform-or-crossplane).

## Consequences

- The right to observe grows by `get` on the managed kinds of the namespaces of placements. They hold no secret; a connection Secret stays unreadable for a2p.
- Crossplane gives each provider every verb on all Secrets and ConfigMaps of its cluster, so the cluster of a provider holds nothing else that matters.
- Whoever can write a `ProviderConfig` can use every role the provider may take. No requested file can.
- An object deleted by hand from the cluster deletes the cloud resource. The chart protects what holds data: a bucket that is not empty is refused by the cloud.
- A resource deleted by hand in the cloud is made again, empty. a2p reports it as an event, because the provider's `Ready` hides it.
