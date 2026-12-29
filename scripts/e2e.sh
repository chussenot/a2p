#!/usr/bin/env bash
# Proves `a2p serve` on the kind cluster, with nothing simulated: the binary, the cluster's
# GitLab, its pipelines and what they provision.
#
#   scripts/e2e.sh terraform    a namespace, from its request to its removal: about 5 minutes
#   scripts/e2e.sh crossplane   a GitLab group, likewise
#   scripts/e2e.sh argocd       a cache, likewise
#   scripts/e2e.sh gitops       Argo CD and GitLab: a merge reaches the cluster by itself, and
#                               neither the loss of GitLab nor of the token removes anything.
#                               It stops, deletes and breaks GitLab: about 25 minutes
#   scripts/e2e.sh agents       the registry of agents: made, limited, suspended, given new tokens
#                               and revoked, while the server runs
#   scripts/e2e.sh recovery     what was accepted is never lost, doubled or without an owner:
#                               servers killed, answers lost, GitLab and the database away
#   scripts/e2e.sh observe      what became of a Capacity is known when nobody asks, dated, and
#                               never guessed: tools, servers, GitLab and Kubernetes away
#   scripts/e2e.sh attribution  who asked, who allowed it, who decided and what became of it, for two
#                               agents, from the records alone, after a restart and a restore
#   scripts/e2e.sh catalog      a reader sees the Capacities of two agents over HTTP, and writes nothing
#   scripts/e2e.sh backstage    the test application of backstage/ shows them in a browser, and says when they
#                               are stale. Leaves a picture in dist/. The only one that needs Node
#   scripts/e2e.sh redis        a redis and what attaches a namespace to it: the credential is made, rotated
#                               and ended in the cluster, where the server never reads it. Two agents
#   scripts/e2e.sh postgresql   a postgresql, likewise, with its plan's connections, and what a user leaves behind
#   scripts/e2e.sh mysql        a mysql, likewise
#   scripts/e2e.sh rabbitmq     a rabbitmq, likewise
#   scripts/e2e.sh kafka        a kafka, likewise
#   scripts/e2e.sh placements   what an operator offers, where an agent may have it, and that a later configuration changes
#                               nothing that exists. Argo CD refuses the Applications that a2p would not have written
#   scripts/e2e.sh operation    the two servers in the cluster: one is killed under load, the token for GitLab is renewed, a chart is
#                               rolled out and taken back, GitLab is away for 10 minutes, the database is restored from its nightly
#                               copy. A real Prometheus has the alerts: each fires on its cause alone: about an hour
#   scripts/e2e.sh crossplane-aws-offline   a placement in an account of AWS that nobody has: who may do what in the cluster, and
#                               that a2p calls nothing ready or gone without an answer of AWS. Proves nothing about AWS.
#                               Downloads 850 MB
#   scripts/e2e.sh crossplane-gcp-offline   likewise in a project of Google Cloud, where in addition no grant is made
#                               before Google has said whose the bucket is. Downloads 180 MB
#   scripts/e2e.sh clusters     a second kind cluster with an Argo CD and a runner of its own: each Capacity is made and observed in its
#                               cluster, and one that is silent takes nothing from the other. Needs 2 GB of memory and 4 GB of disk
#   scripts/e2e.sh upgrade      the version before makes a Capacity of each kind, and this one goes on with them; then
#                               the version before comes back. A2P_FORMER names another commit than the usual one
#   scripts/e2e.sh all          all of the above, in fifteen runs: about 7 and a half hours
#   scripts/e2e.sh rebuild      deletes the cluster with GitLab and all it has, and makes it
#                               again; then takes GitLab's volume away. Alone
#
# Several can be named, one after the other in one run. With A2P_E2E_GO_ON=1 a failed check or a wait in vain does not stop the
# run, which fails at its end: it shows every mistake of a new scenario at once.
#
# It acts as an agent, and as the owner who merges, with the administrator's token. It works
# in a project of its own: root/a2p is renamed for the time of the run and put back at the
# end, whatever happens; the project of the run stays, under a dated name. Argo CD follows
# root/a2p, so it reads the project of the run meanwhile. The records are in a database of the run,
# `e2e`, removed at the end. If the machine stops during a run, the next one starts by
# putting root/a2p back.
#
# The cluster, Terraform's state and the runners are shared, so it refuses to start while a
# Capacity exists. Needs scripts/platform.sh up; tests what is committed.
set -euo pipefail
cd "$(dirname "$0")/.."
usage() { sed -n '2,57p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
[ $# -gt 0 ] || usage
# Some scenarios end by revoking bob or by losing the database, so not all can follow another one.
if [ "$*" = all ]; then
  for scenarios in "terraform crossplane argocd agents" "gitops catalog backstage attribution" recovery observe redis postgresql mysql rabbitmq kafka placements operation crossplane-aws-offline crossplane-gcp-offline clusters upgrade; do
    # shellcheck disable=SC2086 # several words
    scripts/e2e.sh $scenarios
  done
  exit
fi
[ "$*" = rebuild ] || for scenario in "$@"; do
  case "$scenario" in terraform | crossplane | argocd | gitops | agents | recovery | observe | attribution | catalog | backstage | redis | postgresql | mysql | rabbitmq | kafka | placements | operation | crossplane-aws-offline | crossplane-gcp-offline | clusters | upgrade) ;; *) usage ;; esac
done

if [ -n "$(git status --porcelain -- cmd internal go.mod scripts terraform platform capacity templates backstage .gitlab-ci.yml)" ]; then
  echo "commit first: the binary and the project of the run must be the same commit" >&2
  exit 1
fi

# UCP's official tests, at a commit: they have no release.
conformance=c30531e47498c2c2ffc34b084e659d80e102add0
export CONFORMANCE="${XDG_CACHE_HOME:-$HOME/.cache}/a2p/ucp-conformance-$conformance"
if [ ! -d "$CONFORMANCE" ]; then
  mkdir -p "$(dirname "$CONFORMANCE")"
  new="$(mktemp -d "$CONFORMANCE.XXXXXX")"
  git -C "$new" init -q
  git -C "$new" fetch -q --depth 1 https://github.com/Universal-Commerce-Protocol/conformance "$conformance"
  git -C "$new" checkout -q FETCH_HEAD
  mv "$new" "$CONFORMANCE"
fi
mise run build >/dev/null
exec python3 -I scripts/e2e.py "$@"
