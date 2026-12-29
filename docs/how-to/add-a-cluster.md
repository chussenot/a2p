---
title: Add a cluster
description: Let a2p have Capacities made in another cluster than its own, and read there what became of them.
audience: contributors
---

# Add a cluster

A [placement](offer-a-plan.md) is in the cluster of a2p unless it names another one. Then what is requested there is made by the Argo CD of that cluster, and a2p reads it with a
token that can only `get` ([why](../explanation/decisions/0025-several-clusters.md)). No answer to an agent names it: they have one list, whatever the cluster. But `/readyz`, which needs no
credential, has the names of all clusters, so choose names that may be read.

`scripts/e2e.sh clusters` does what is on this page with a second kind cluster, called `far` here. No cluster of a cloud was added yet.

## Prepare the cluster

It needs a way to GitLab, and a2p needs one to its API.

1. Install Argo CD there, from `platform/argocd/`, and give it a token that can read the repository.
2. In the repository, make a directory for what this cluster has, here `platform/far/`, with an Application for each of these:

    | Application | From | For |
    |---|---|---|
    | `a2p` | `platform/a2p` | What a2p can read there, and what the cluster refuses |
    | `a2p-placement-far` | `capacity/argocd/far` | What agents requested, [made as for any placement](offer-a-plan.md#prepare-a-placement) |
    | `gitlab-runner` | `platform/gitlab-runner` | Only when Terraform makes a `namespace` there |

    Do not put them into `platform/apps/`: the first cluster would make everything a second time.

3. Apply `platform/root.yaml` there, with `path: platform/far`. Its name stays `platform`: the cluster lets no other Application deliver those of the platform.

### For a namespace

Terraform reaches the cluster in which its job runs. So the cluster has a runner of its own, with tags that no other one has:

1. Make two runners for the project of the requests, with the tags `far-plan` and `far-apply`. The second one takes jobs of protected branches only. Write their tokens to the Secret
   `runners` in the namespace `gitlab-runner`, as `plan` and `apply`.
2. Load the image of `a2p-terraform` into the cluster.
3. Include [the template](../reference/a2p-terraform.md) once more in `.gitlab-ci.yml`, with `placement: far` and these tags.

From then on every merge request waits for a plan of this cluster too: while its runner is away, nothing can be merged.

## Say it in the configuration

1. Make the token, and take the authority of the API server:

   ```bash
   kubectl --context FAR -n a2p create token server --duration=720h >far.token
   ```

2. Add the cluster, and name it in the placement:

   ```json
   "clusters": {
     "far": {"url": "https://10.4.0.2", "ca_file": "/etc/a2p/far/ca.crt", "token_file": "/etc/a2p/far/token"}
   },
   "placements": [
     {"name": "far", "provider": "kubernetes", "cluster": "far", "environment": "development",
      "argocd": {"project": "a2p-far", "repository": "http://gitlab.gitlab.svc/root/a2p.git",
                 "revision": "3641bdfe3f2c1eac7e86cfc02887af7c6d932a8b"}}
   ]
   ```

3. Give every server the same file, and restart one after the other. `/readyz` then has a line `kubernetes/far`.
4. [Offer something there](offer-a-plan.md#declare-the-offering), an `attachment` too.

**A service of this cluster can be used from a namespace of this cluster only**, so offer a `namespace` with it:

- Name both placements in that offering, `"placements": ["local", "far"]`. It takes the place of the one that a2p has by itself, so without `local` nobody gets a namespace there any more.
- An agent gets the first of these placements that its policy opens, and cannot choose. So one whose policy opens both has every namespace in `local`, and can never use a service of `far`. Let an agent
  work in one cluster: open `far` alone in [its policy](offer-a-plan.md#open-it-to-an-agent), or register another agent for it.

**Renew the token before it ends.** Nothing does it by itself. A server reads the new one from the file at its next call, and an [alert](answer-an-alert.md#a2pcredentialends) says when nobody did.

## When it is silent

Its Capacities become `unknown`, with the reason that Kubernetes did not answer, and after 10 minutes there is [an alert](answer-an-alert.md#a2pcannotsee). Those of the other clusters are
as before: the server has a few observers for each. `/readyz` answers 503 and names it, while `/servez` stays at 200, so
agents are still served. In that cluster they can change and release what they have, which is executed once it is back. Nothing new can be asked for there: a2p would not know whether the name
is free, and answers 503 with a time to try again. While the cluster refuses the token, that answer is 502.

## Take it away

Release what is in its placements first. **A cluster that has a Capacity cannot be taken out of the configuration**: the server does not start. Nor can the name of a placement get another cluster
later: it stands for the first one for ever.

**A placement that goes to another cluster gets a new name**, also when nothing was ever made in it. A server that still runs with the former configuration would refuse to work on what the others make there. One of
a version before `clusters` does not notice, and would take it for released. So go back to such a version only when nothing lives in another cluster.
