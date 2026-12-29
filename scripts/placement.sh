#!/usr/bin/env bash
# Writes the files that the platform needs so that Crossplane makes Capacities in one account of AWS
# (docs/how-to/make-with-crossplane-on-aws.md). It asks nobody and commits nothing: review them, then merge.
#
# Run it twice, with a commit after each. The first time it writes the issuer into the chart of an access. The second
# time it writes the placement, which has the charts of that commit and not those of a branch (scripts/rollout.sh).
#
#   scripts/placement.sh crossplane-aws NAME ACCOUNT ISSUER
#
#   NAME      of the placement, as the configuration of a2p has it: lower-case letters, digits and hyphens
#   ACCOUNT   the 12 digits of the account
#   ISSUER    of the cluster's ServiceAccount tokens, as https://oidc.example.com/id/a2p
set -euo pipefail
cd "${A2P_ROOT:-$(dirname "$0")/..}" # the first is for scripts/platform_test.sh
fail() { echo "placement: $*" >&2; exit 1; }

if [ $# != 4 ] || [ "$1" != crossplane-aws ]; then
  sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
  exit 2
fi
name="$2" account="$3" issuer="$4"
[[ "$name" =~ ^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$ ]] || fail "not the name of a placement: $name"
[[ "$account" =~ ^[0-9]{12}$ ]] || fail "not an account of AWS: $account"
[[ "$issuer" =~ ^https://[a-z0-9.-]+(/[A-Za-z0-9._/-]+)?$ ]] || fail "not the address of an issuer: $issuer"
applications=platform/a2p/applications.yaml
if [ -e "platform/apps/a2p-placement-$name.yaml" ] || grep -q "^  parent\.a2p-placement-$name:" "$applications"; then
  fail "there is a placement $name already: a name means one place for ever"
fi

charts="platform/object-storage-aws platform/access-aws" issuers=platform/access-aws/files/issuers/$name
# shellcheck disable=SC2086 # two paths
commit="$(git log -1 --format=%H -- $charts)"
if [ "$(git show "$commit:$issuers" 2>/dev/null)" != "$issuer" ]; then
  echo "$issuer" >"$issuers"
  echo "$issuers is written: commit it, and run the same command again"
  exit
fi

# application NAME PATH ABOUT: one of the platform, for the whole cluster.
application() {
  cat >"platform/apps/$1.yaml" <<YAML
# $3
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: $1
  namespace: argocd
  finalizers:
    - resources-finalizer.argocd.argoproj.io
spec:
  project: default
  source:
    repoURL: http://gitlab.gitlab.svc/root/a2p.git
    targetRevision: main
    path: $2
  destination:
    server: https://kubernetes.default.svc
  syncPolicy:
    automated:
      prune: true
      selfHeal: true
    # The kinds of Crossplane, then those of the providers, exist once these run: retry until then.
    retry:
      limit: 20
      backoff:
        duration: 10s
        factor: 2
        maxDuration: 1m
    syncOptions:
      - SkipDryRunOnMissingResource=true
YAML
}
application aws-provider platform/aws-provider "Crossplane's providers for AWS, for the placements of the module crossplane-aws."
application "placement-$name" platform/placement-aws "What the placement $name needs in the cluster: its namespaces, its rights, its project."
sed -i "s|^    path: platform/placement-aws\$|&\n    helm:\n      valuesObject:\n        placement: $name\n        account: \"$account\"|" "platform/apps/placement-$name.yaml"
# What agents request there is applied like what they request in the placement local.
sed "s/a2p-placement-local\$/a2p-placement-$name/; s/placement local,/placement $name,/; s,capacity/argocd/local\>,capacity/crossplane-aws/$name," \
  platform/apps/a2p-placement-local.yaml >"platform/apps/a2p-placement-$name.yaml"
sed -i "0,/^  # For each chart of platform/s|^  # For each chart of platform/|  parent.a2p-placement-$name: a2p-$name http://gitlab.gitlab.svc/root/a2p.git $commit object-storage-aws access-aws\n&|" "$applications"
grep -q "^  parent\.a2p-placement-$name: " "$applications" || fail "$applications has no longer the line before which a placement goes"
mkdir -p "capacity/crossplane-aws/$name"
cat >"capacity/crossplane-aws/$name/README.md" <<MD
# Requested in the placement $name

\`a2p serve\` writes here, through merge requests: one file per Capacity, \`<kind>/<name>.json\`, an Argo CD
Application that installs the chart \`platform/<kind>-aws/\`. Do not edit them by hand: a file that goes away
is a bucket or a role that Crossplane removes from the account. The Application
[\`a2p-placement-$name\`](../../../platform/apps/a2p-placement-$name.yaml) applies them.
MD
echo "the placement $name is written: review it with git status, commit it, and declare it in the configuration of a2p"
