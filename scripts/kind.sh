#!/usr/bin/env bash
# A Kubernetes cluster on this machine, in one Docker container (kind).
#
#   scripts/kind.sh up              create the cluster `a2p` and wait until it is ready
#   scripts/kind.sh load IMAGE...   pull images on the host and copy them into the node
#   scripts/kind.sh down            delete the cluster and its disk
#
# In a cloud session the node has no outbound network, so a pod cannot pull its
# image: `load` it first. `kind load docker-image` does not work with Docker's
# containerd image store, which keeps an index of platforms it did not download.
set -euo pipefail

name="${KIND_CLUSTER:-a2p}"
here="$(cd "$(dirname "$0")" && pwd -P)"

case "${1:-}" in
  up)
    if grep -qx "$name" <<<"$(kind get clusters 2>/dev/null)"; then
      echo "cluster $name exists"
    else
      kind create cluster --name "$name" --config "$here/kind.yaml" --wait 180s
    fi
    ;;
  load)
    shift
    [ $# -gt 0 ] || { echo "usage: scripts/kind.sh load IMAGE..." >&2; exit 2; }
    platform="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')"
    nodes="$(kind get nodes --name "$name")"
    [ -n "$nodes" ] || { echo "no cluster $name: scripts/kind.sh up" >&2; exit 1; }
    for image in "$@"; do
      docker image inspect "$image" >/dev/null 2>&1 || docker pull --quiet --platform "$platform" "$image"
      for node in $nodes; do
        docker save --platform "$platform" "$image" |
          docker exec -i "$node" ctr --namespace k8s.io images import --digests --snapshotter overlayfs - >/dev/null
        echo "loaded $image into $node"
      done
    done
    ;;
  down)
    kind delete cluster --name "$name"
    ;;
  *)
    sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
