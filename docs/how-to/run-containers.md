---
title: Run containers and a Kubernetes cluster
description: Run Docker containers and a one-node kind cluster on a Claude Code cloud machine, load images into it, and remove it.
audience: contributors
---

# Run containers and a Kubernetes cluster

In a cloud session the session hook starts the Docker daemon. `kind` and `kubectl`
are pinned in `mise.toml`.

## Run a container

```bash
docker run --rm --memory 512m alpine:3.21 echo ok
```

- Pulling an image works if the environment's network policy allows its registry.
- A process **inside** a container has no outbound network. To give it some, pass
  the session's proxy and CA: `/root/.ccr/README.md`, section "docker build / docker
  run".
- Set `--memory`. Without it, a container that grows takes the memory of every agent.

## Start the cluster

```bash
scripts/kind.sh up        # cluster `a2p`, ready in about 30 s (70 s the first time)
kubectl get nodes
```

`mise run kind -- up` is the same command. If the cluster exists and is stopped, as
after a restart of the machine, `up` starts it again with its loaded images.

To have every cloud session start with the cluster, add the variable `A2P_KIND=up`
to the environment of the session (claude.ai, the environment's settings). The
session hook then runs `scripts/kind.sh up` and tells the session the result. It is
off by default: a session that needs no cluster would pay for one. To have Argo CD,
Crossplane and GitLab in it too, see [Run the platform](run-platform.md#start).

`kubectl` talks to it at once: kind writes the context `kind-a2p` to
`~/.kube/config`. For another name, set `KIND_CLUSTER` for every `scripts/kind.sh`
and `scripts/platform.sh` command: `KIND_CLUSTER=test scripts/kind.sh up` creates the context `kind-test`.

The cluster is created from [`scripts/kind.yaml`](../../scripts/kind.yaml). Use it
for any other cluster on a cloud machine: without its two settings, no cluster
starts there ([what they do](../reference/harness.md#session-machine)).

## Load an image

A pod cannot pull an image: the node has no outbound network. Load it first.

```bash
scripts/kind.sh load nginx:alpine          # pulls on the host if needed, then copies
kubectl create deployment web --image=nginx:alpine
```

The same command loads an image you built with `docker build`. Do not use
`kind load docker-image`: it fails with Docker's containerd image store
(`content digest ... not found`).

A pod whose image has the tag `latest`, or none, always pulls and so never starts:
give images a version tag, or set `imagePullPolicy: IfNotPresent`.

## Remove the cluster

```bash
scripts/kind.sh down
```

This frees the node's disk and memory, and deletes the data of what ran in it, without a copy. If the platform
is in it, run [`scripts/platform.sh down`](run-platform.md#remove) first: it saves the requests you accepted and a2p's database, which are nowhere
else. The node
image (1.3 GB) stays for the next `up`; `docker system prune --all` removes it, with
every other image no container uses.

When the Docker daemon restarts, the cluster comes back by itself with its loaded
images, and every pod restarts once. Run `scripts/kind.sh up` then too: it makes an address that no pod has unreachable again.
Without it the gateway of a cloud session answers there, with 403. After a restart of the machine, run
`scripts/kind.sh up` (or `scripts/platform.sh up`), which waits until it answers.
