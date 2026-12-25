---
title: Add or remove a GitLab group
description: Create, change, check and remove a group of the cluster's GitLab by committing a file in platform/gitlab-groups/.
audience: contributors
---

# Add or remove a GitLab group

Each group of the cluster's GitLab written by hand is one `Group` object in
[`platform/gitlab-groups/`](../../platform/gitlab-groups/). Those that agents requested are in
`platform/a2p-groups/`: do not edit them by hand. Argo CD applies the object;
Crossplane's provider for GitLab creates the group. The platform must be
[running](run-platform.md#start), and the commit must be on the branch checked out in
the main checkout ([what Argo CD sees](run-platform.md#change-what-runs)).

## Add a group

1. Copy [`sandbox.yaml`](../../platform/gitlab-groups/sandbox.yaml) to
   `platform/gitlab-groups/NAME.yaml`.
2. Change `metadata.name`, and `name`, `path` and `description` under `forProvider`.
   Keep `removeFinalizerOnPendingDeletion: true`
   ([why](../explanation/decisions/0004-crossplane-packages.md#consequences));
   `scripts/platform_test.sh` fails without it.
3. For a subgroup, name the parent's object, not its path, and give the object a sync
   wave one higher than its parent's (a group without one has 0):

   ```yaml
   metadata:
     annotations:
       argocd.argoproj.io/sync-wave: "1"
   spec:
     forProvider:
       parentIdRef:
         name: platform
   ```

   Argo CD then removes the subgroup before its parent. In the other order GitLab
   never marks the subgroup as removed, and its object stays for good.
   `scripts/platform_test.sh` fails when a subgroup has no wave; it does not compare
   the wave with the parent's.

4. Commit the file. The group is in GitLab about 45 seconds later.

## Check it

```bash
scripts/gitlab.sh groups      # the groups GitLab has: one full path per line
scripts/platform.sh status    # ends with the Group objects
```

The Application `gitlab-groups` is `Healthy` once every group exists in GitLab, and
`Degraded` when Crossplane cannot create or update one.

If a group does not appear, read the object's conditions and events:

```bash
kubectl -n gitlab-groups describe groups.groups.gitlab.m.crossplane.io NAME
```

If the provider's token expired, [renew it](run-platform.md#renew-the-gitlab-token).

## Change a group

Edit its object and commit. A change made with `kubectl` to the object is undone.

## Remove a group

Delete its object, or its file, and commit. About a minute later the group is no longer
in `scripts/gitlab.sh groups`. GitLab only schedules it for removal: it renames it
`PATH-deletion_scheduled-ID` and keeps it for days.

Remove the subgroups of a group in the same commit as the group, or before it.

## What is not managed

Projects and members are not managed from the repository yet. There is no `Composition`
either: one object makes one group. The groups exist only in this
cluster's GitLab, so a new cluster creates them again, empty.
