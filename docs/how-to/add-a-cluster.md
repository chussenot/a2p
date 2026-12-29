---
title: Add a cluster
description: Let a2p have Capacities made in another cluster than its own, and read there what became of them.
audience: contributors
---

# Add a cluster

A [placement](offer-a-plan.md) is in the cluster of a2p unless it names another one. What is requested in another one is made by the tools of that cluster: an Argo CD of its own, and for a
`namespace` a runner of its own. a2p reads it with a token that can only `get` ([why](../explanation/decisions/0025-several-clusters.md)). No answer to an agent names it: they have one list,
whatever the cluster. But anybody can read the names of all clusters at `/readyz`, without a credential, so choose names that may be read.

`scripts/e2e.sh clusters` does what is on this page with a second kind cluster. Here the cluster and its placement are both called `far`, and `FAR` is its context in `kubectl`. No cluster of a
cloud was added yet.

## Prepare the cluster

a2p needs a way to its API server, and the cluster needs one to GitLab. Every file names GitLab as `http://gitlab.gitlab.svc`, so this name must lead to it there too: make a Service `gitlab` in a
namespace `gitlab`, with the port 80, and an EndpointSlice with the address of GitLab.

1. Install Argo CD there:

   ```bash
   kubectl --context FAR apply --server-side -k platform/argocd
   ```

2. Give it a token of its own: a deploy token of the project `root/a2p` with `read_repository`, in a Secret like [that of the first cluster](run-platform.md#renew-the-tokens). In GitLab, **do not
   call the token `argocd`**: `scripts/gitlab.sh argocd` deletes every other one of that name. Renew it yourself.
3. In the repository, make a directory for what this cluster has, here `platform/far/`, with an Application for each of these:

    | Application | From | For |
    |---|---|---|
    | `a2p` | `platform/a2p` | What a2p can read there, and what the cluster refuses |
    | `a2p-placement-far` | `capacity/argocd/far` | What agents requested. Make it, its project and its line [as for any placement](offer-a-plan.md#prepare-a-placement), but in this directory |
    | `gitlab-runner` | `platform/gitlab-runner` | Only when Terraform makes a `namespace` there |

    Do not put them into `platform/apps/`: the first cluster would make everything a second time. `scripts/platform_test.sh` knows that directory only, and fails on the line of this placement.

4. Load the image of the attachments, `image:` in `platform/attachment/values.yaml`. It is built on this machine, and no registry has it. The cluster must be able to get the other images that `platform/` names.
5. Apply `platform/root.yaml` there, with `path: platform/far`. Its name stays `platform`: the cluster lets no other Application deliver those of the platform.

### For a namespace

Terraform reaches the cluster in which its job runs. So the cluster has a runner of its own, with tags that no other one has:

1. Make two runners for the project of the requests, with the tags `far-plan` and `far-apply`. The second one takes jobs of protected branches only. Do not begin their descriptions with `terraform-`:
   `scripts/gitlab.sh` deletes such a runner when it did not make it. Write their tokens to the Secret `runners` in the namespace `gitlab-runner`, as `plan` and `apply`.
2. Include [the template](../reference/a2p-terraform.md#jobs) once more in `.gitlab-ci.yml`, with `placement: far`, these tags, and the rest as for `local`. [Send it](run-platform.md#send-this-repository-to-gitlab).
3. Load the image of `a2p-terraform` that `.gitlab-ci.yml` of the branch `pipelines` now names: the runner downloads none. A push that changes the program gives it another name, and loads it into the
   first cluster only. Load it here each time.

From then on every merge request waits for a plan of this cluster too: while its runner is away or lacks the image, nothing can be merged.

## Say it in the configuration

1. Make the token, and take the authority of the API server:

   ```bash
   kubectl --context FAR -n a2p create token server --duration=720h >far.token
   kubectl --context FAR config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d >far.crt
   ```

   Give both to every server, as files that only a2p can read. For the servers in the cluster, [mount them](run-a2p-in-the-cluster.md#change-the-configuration).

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

**Renew the token before it ends.** Nothing does it by itself. A server reads the new one from the file at its next call, and an [alert](answer-an-alert.md#a2pcredentialends) says when nobody did.

## Offer a namespace with a service

A service of this cluster can be used from a namespace of this cluster only. So offer a `namespace` with it:

- Name both placements in that offering, `"placements": ["local", "far"]`. It takes the place of the one that a2p has by itself, so without `local` nobody gets a namespace there any more.
- An agent gets the first of these placements that its policy opens, and cannot choose. So one whose policy opens both has every new namespace in `local`, and can never use a service of `far`. Let an
  agent work in one cluster: open `far` alone in [its policy](offer-a-plan.md#open-it-to-an-agent), which closes what a2p offers itself, or register another agent for it.

## When it is silent

Its Capacities become `unknown`, with the reason that Kubernetes did not answer, and after 10 minutes there is [an alert](answer-an-alert.md#a2pcannotsee). Those of the other clusters are
as before, because each cluster has observers of its own. `/readyz` answers 503 and names it, while `/servez` stays at 200, so agents are still served.

| An agent asks in that cluster for | Answer |
|---|---|
| A change or a release | Accepted, and executed once the cluster is back |
| Something new | 503, with a time to try again: a2p does not know whether the name is free. While the cluster refuses the token, 502 |

## Change it

- **Its address, its authority or its token**: correct them under the same name. A cluster that was built again has other ones. The first two need a restart of every server.
- **The cluster of a placement**: never. The name of a placement stands for its first cluster for ever, so a placement in another one gets a new name, also when nothing was ever made in it.
  Otherwise a server that still runs with the former configuration refuses every request that writes, from the first Capacity there on. One of a version before `clusters` does not notice, and takes
  what is there for released: go back to such a version [only when nothing lives in another cluster](run-the-database.md#migrate).

## Take it away

1. [Release what is in its placements](offer-a-plan.md#take-it-away), as for any placement. Then remove the placements, their offerings and the cluster from the configuration, and restart every server. A
   server does not start without a cluster in which a Capacity lives.
2. If it has a runner, take its template out of `.gitlab-ci.yml` and send that. Only then delete the two runners: without them, every merge request would wait for a job that nobody takes.
3. Remove `platform/far/`, `capacity/argocd/far/`, the `AppProject` and the line of the placement, in one commit, and delete the deploy token.
