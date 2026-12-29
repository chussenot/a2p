---
title: Recover from a loss
description: What to do when the server, a credential, GitLab, the database or the whole cluster is lost, in which order, and what nobody can bring back.
audience: users
---

# Recover from a loss

Losing a part of a2p removes no resource: [what still holds](../explanation/control-plane.md#what-still-holds-when-something-is-lost). So first find out what is lost:

```bash
scripts/platform.sh status                 # Argo CD, GitLab, the database; WRONG: names what Argo CD cannot compare
curl --cacert ~/.config/a2p/serve/tls.crt https://127.0.0.1:8443/readyz
```

## Before anything is lost

```bash
scripts/database.sh backup a2p.dump        # who asked, who may, and the history
scripts/gitlab.sh backup main.bundle       # what must exist
```

Take both together, in this order, regularly, and keep them elsewhere: what was merged in between is then on `main`, from where the import takes it. `scripts/platform.sh down` takes both; `scripts/kind.sh down` takes none.

The cluster also saves the database [every night](run-the-database.md#back-up-and-restore), beside it: `scripts/database.sh fetch FILE` takes the latest copy, and one from before the loss [by its name](run-the-database.md#back-up-and-restore).

## Which one is lost

| Lost | Do |
|---|---|
| The server | Start it again. It finishes what it had begun |
| Its GitLab or Kubernetes token | [`scripts/a2p.sh setup`](run-the-server.md#rotate-the-tokens); for the servers in the cluster [`scripts/a2p.sh cluster`](run-a2p-in-the-cluster.md#renew-the-credentials) |
| An agent's token | [`a2p agent rotate-token`](manage-agents.md#replace-a-token) |
| A reader's token, as Backstage's | [`a2p reader rotate-token`](manage-readers.md#replace-the-token) |
| Argo CD's or Crossplane's token | [Renew it](run-platform.md#renew-the-tokens) |
| An administrator's password | [`scripts/database.sh admin`](run-the-database.md#add-an-administrator-or-replace-a-lost-password) |
| The database, or its records | [Restore it](run-the-database.md#back-up-and-restore), then [take over from GitLab](run-the-database.md#after-a-restore) what is newer |
| The database, without a backup | `scripts/database.sh setup`, then the same import. Owners come back; policies, tokens, [readers](manage-readers.md) and the history do not |
| GitLab, and its volume is there | [Start it, or repair it](run-platform.md#when-something-is-wrong) |
| GitLab's volume | [Fill the new one from the backup](run-platform.md#save-and-restore-gitlabs-main), then [tell a2p](run-the-database.md#after-gitlab-was-made-again) |
| The service of an attachment, for good | [End the attachment by hand](run-the-server.md#end-an-attachment-that-cannot-be-removed) once its release is merged |
| A bucket in Google Cloud, or objects in it, deleted by somebody or by a release | [Bring it back](#a-bucket-that-was-deleted-in-google-cloud) within the days of soft delete of its plan |
| The cluster | All of it, [below](#the-whole-cluster) |
| [Another cluster](add-a-cluster.md) that a2p reads | It alone, [below](#another-cluster) |
| A credential, to a thief | [What it could do, and how to end it](run-the-server.md#if-a-token-of-the-server-is-stolen) |

## The whole cluster

1. Start the platform with the saved `main`. Argo CD and the pipeline make every resource again, empty: what was *in* a cache, a service or a namespace is gone. What is in AWS or Google Cloud was not lost:
   Terraform has its states there, and Crossplane takes it over, [in AWS](make-with-crossplane-on-aws.md#after-the-loss-of-the-cluster) as [in Google Cloud](make-with-crossplane-on-gcp.md#after-the-loss-of-the-cluster).

   ```bash
   GITLAB_MAIN=main.bundle scripts/platform.sh up
   ```

2. Bring the records back, before a server starts. [Stop those in the cluster](run-a2p-in-the-cluster.md#stop-them), then:

   ```bash
   scripts/database.sh setup
   scripts/database.sh restore a2p.dump
   ```

3. [Tell a2p that GitLab is another one](run-the-database.md#after-gitlab-was-made-again), and take over what the records lack. In
   `config.json`, correct also each address that `scripts/a2p.sh setup` names, such as `kubernetes.url`: a new cluster has another port. Withdraw
   again [the rights that the restore brought back](run-the-database.md#back-up-and-restore), and make each named administrator again with
   `scripts/database.sh admin NAME`: a backup has no logins.
4. Start the server, and compare:

   ```bash
   dist/a2p capacity list        # all `ready`, observed seconds ago
   ```

   Every attachment has another password. One whose namespace or service was made after its last attempt is `degraded`:
   [make Argo CD deliver it](run-the-server.md#repair-a-degraded-attachment).

## Another cluster

The first cluster goes on, and what was in this one is `unknown` until it is back:

1. [Prepare it](add-a-cluster.md#prepare-the-cluster) as for the first time. What is in the repository is still there; the tokens of its Argo CD and of its runners were in the cluster, so make new ones. Argo CD
   then makes again, empty, what is on `main`.
2. If it had a `namespace`, start a pipeline of `main` in GitLab. Its job `apply` makes them all again.
3. [Correct its address, authority and token](add-a-cluster.md#change-it) under the same name.
4. Compare, and repair each `degraded` attachment, as for [the whole cluster](#the-whole-cluster).

## A bucket that was deleted in Google Cloud

**Unproven**: no project has seen it. The commands are those of Google, for [buckets](https://docs.cloud.google.com/storage/docs/use-soft-deleted-buckets) and for
[objects](https://docs.cloud.google.com/storage/docs/use-soft-deleted-objects). You need `roles/storage.admin` in the project.

When only objects were deleted, an agent whose access is `read-write` [brings them back itself](use-object-storage.md#bring-back-what-was-deleted). For a bucket:

1. Have the agent release the storage, if it lives, and request another one. Google brings back no bucket while there is one of its name, and Crossplane makes an empty one at once: the release removes that.
2. Find the bucket, and bring it back with its number: the one that was deleted first, if there are two. It is empty as yet:

   ```bash
   gcloud storage ls --buckets --soft-deleted --full --project=example-a2p-dev
   gcloud storage restore "gs://a2p-os-stems-3f9a1c20b7e4#1798502400000000"
   ```

3. Bring back the objects, each with its number:

   ```bash
   gcloud storage ls --soft-deleted "gs://a2p-os-stems-3f9a1c20b7e4/**"
   gcloud storage restore "gs://a2p-os-stems-3f9a1c20b7e4/greeting#1798502400000000"
   ```

4. Copy what is wanted into the bucket of the new storage. Then delete this one, which a2p does not know any more:

   ```bash
   gcloud storage rm --recursive gs://a2p-os-stems-3f9a1c20b7e4
   ```

## What nobody can bring back

- What was in a cache, a service or a bucket of an agent: a2p backs up none. Google Cloud keeps [what was deleted there](#a-bucket-that-was-deleted-in-google-cloud) for some days.
- Requests that were neither merged nor in a backup of the database. The agents ask again.
- Merge requests and their comments, once GitLab's volume is lost. Their numbers, times and authors are in the database.
- The history since the last backup of the database, except each Capacity's last request, which is on `main`.
