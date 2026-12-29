---
title: Roll out a version
description: Give a new chart, root module or offering's settings to the Capacities that exist, first to one and then to all, and take it back.
audience: maintainers
---

# Roll out a version

The file of a Capacity says which version runs for it: the commit of the chart for Argo CD, also when [Crossplane](make-with-crossplane-on-aws.md) makes it, the number of the root module for Terraform. A change of the chart on `main` reaches nobody, and an agent that
changes its Capacity keeps the version. You give another one with `scripts/rollout.sh`, by merge requests in GitLab.

It is for what an [offering](offer-a-plan.md) made, in `capacity/`. What a2p offers itself follows `main`: there a merged chart reaches everybody at once.

## See what runs

```bash
scripts/rollout.sh local-b
```

```text
attachment         3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b   1
redis              3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b   4
```

`NOT LISTED` beside a version means that the cluster refuses every change of these Capacities: [list it again](#a-chart).

## A chart

1. Change the chart in `platform/`, and merge that. Take the commit of `main` that has it:

   ```bash
   git log -1 --format=%H origin/main -- platform/redis
   ```

2. List it beside the former one, in the ConfigMap `a2p-applications` of [`platform/a2p/applications.yaml`](../../platform/a2p/applications.yaml). Merge, and
   [send it to GitLab](run-platform.md#send-this-repository-to-gitlab), which also loads the images of every chart that is listed:

   ```yaml
   parent.a2p-placement-local-b: |-
     a2p-local-b http://gitlab.gitlab.svc/root/a2p.git FORMER redis postgresql mysql rabbitmq kafka attachment
     a2p-local-b http://gitlab.gitlab.svc/root/a2p.git NEW redis postgresql mysql rabbitmq kafka attachment
   ```

   The images are loaded into the cluster of a2p only. See that [another cluster](add-a-cluster.md) can get them.

3. Give it to one Capacity. The command makes a merge request, and names who is in it:

   ```bash
   scripts/rollout.sh local-b redis --to NEW --first 1
   ```

4. Merge it. When the Capacity is `ready` again in `dist/a2p capacity list`, give it to the others with the same command without `--first`.
5. Write the new commit as the `revision` of the placement into the [configuration](../reference/cli.md#placements), so that new Capacities get it, and replace the servers.
6. Merge or close the creations that were open before step 5: they have the former commit, and the script reads only `main`. When `scripts/rollout.sh local-b` then says that nobody has it, take its line off the list. **Not before**: without it the cluster refuses every change of a Capacity that has it.

In a placement of [Crossplane](make-with-crossplane-on-aws.md), the list has the charts, `object-storage-aws` and `access-aws`, or `-gcp`, and the command takes the kind, `object-storage` or `access`.

An attachment whose new chart changes nothing but its jobs stays as it is and is `ready`: Argo CD does not compare jobs. The new ones run at its next rotation, or when it is released.

A new image, or other settings, start the pod again: a service has one, and does not answer meanwhile.

**To take it back**, run the command with the former commit, with or without `--first`. That works as long as it is listed.

## A root module

Add the directory with the next number to `terraform/modules/`, [as for a first one](write-a-root-module.md), merge it and send it. The image that this builds has all versions. Then:

```bash
scripts/rollout.sh local namespace --to 2 --first 1
```

Read the plan in the merge request before you merge. A version stays in the repository while a file names it.

## The settings of an offering

An offering whose settings you changed gives them to new Capacities only. This gives them to those that exist, with the configuration of a server:

```bash
scripts/rollout.sh local-b redis --settings ~/.config/a2p/serve/config.json --first 1
```

`storage_mib` cannot change for them: a volume keeps its size, and the command refuses it.
