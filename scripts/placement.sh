#!/usr/bin/env bash
# Writes the files that the platform needs so that Crossplane makes Capacities in one account of AWS, or in one project of
# Google Cloud (docs/how-to/make-with-crossplane-on-aws.md, make-with-crossplane-on-gcp.md). It asks nobody and commits
# nothing: review them, then merge.
#
# Run it twice, with a commit after each. The first time it writes into the chart of an access whose pods are trusted. The
# second time it writes the placement, which has the charts of that commit and not those of a branch (scripts/rollout.sh).
#
#   scripts/placement.sh crossplane-aws NAME ACCOUNT ISSUER
#   scripts/placement.sh crossplane-gcp NAME PROJECT NUMBER AUDIENCE
#
#   NAME      of the placement, as the configuration of a2p has it: lower-case letters, digits and hyphens
#   ACCOUNT   the 12 digits of the account
#   ISSUER    of the cluster's ServiceAccount tokens, as https://oidc.example.com/id/a2p
#   PROJECT   the id of the project of Google Cloud, and NUMBER its number
#   AUDIENCE  the output `audience` of terraform/bootstrap/gcp
set -euo pipefail
cd "${A2P_ROOT:-$(dirname "$0")/..}" # the first is for scripts/platform_test.sh
fail() { echo "placement: $*" >&2; exit 1; }

case "${1:-} $#" in
  "crossplane-aws 4" | "crossplane-gcp 5") module="$1" cloud="${1#crossplane-}" name="$2" account="$3" ;;
  *)
    sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
[[ "$name" =~ ^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$ ]] || fail "not the name of a placement: $name"
charts="platform/object-storage-$cloud platform/access-$cloud"
if [ "$cloud" = aws ]; then
  whom="$4" trusted="platform/access-aws/files/issuers/$name" about="Crossplane's providers for AWS" gone="a bucket or a role that Crossplane removes from the account"
  [[ "$account" =~ ^[0-9]{12}$ ]] || fail "not an account of AWS: $account"
  [[ "$whom" =~ ^https://[a-z0-9.-]+(/[A-Za-z0-9._/-]+)?$ ]] || fail "not the address of an issuer: $whom"
else
  number="$4" trusted="platform/access-gcp/files/pools/$name" about="Crossplane's provider for Google Cloud" gone="a bucket or a grant that Crossplane removes from the project"
  charts+=" platform/object-storage-aws/files platform/object-storage-aws/templates/record.yaml" # what they have links to
  [[ "$account" =~ ^[a-z][a-z0-9-]{4,28}[a-z0-9]$ ]] || fail "not the id of a project of Google Cloud: $account"
  [[ "$number" =~ ^[1-9][0-9]{0,19}$ ]] || fail "not the number of a project of Google Cloud: $number"
  if [ "$5" = "$account.svc.id.goog" ]; then
    whom="projects/$number/locations/global/workloadIdentityPools/$5" # the one that GKE makes for this project
  elif [[ "$5" =~ ^//iam\.googleapis\.com/(projects/$number/locations/global/workloadIdentityPools/[a-z0-9-]+)/providers/[a-z0-9-]+$ ]]; then
    whom="${BASH_REMATCH[1]}"
  else
    fail "not an audience for pods of this project: $5"
  fi
fi
applications=platform/a2p/applications.yaml
if [ -e "platform/apps/a2p-placement-$name.yaml" ] || grep -q "^  parent\.a2p-placement-$name:" "$applications"; then
  fail "there is a placement $name already: a name means one place for ever"
fi

# shellcheck disable=SC2086 # paths without a space
commit="$(git log -1 --format=%H -- $charts)"
if [ "$(git show "$commit:$trusted" 2>/dev/null)" != "$whom" ]; then
  echo "$whom" >"$trusted"
  echo "$trusted is written: commit it, and run the same command again"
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
application "$cloud-provider" "platform/$cloud-provider" "$about, for the placements of the module $module."
application "placement-$name" "platform/placement-$cloud" "What the placement $name needs in the cluster: its namespaces, its rights, its project."
sed -i "s|^    path: platform/placement-$cloud\$|&\n    helm:\n      valuesObject:\n        placement: $name\n        account: \"$account\"|" "platform/apps/placement-$name.yaml"
# What agents request there is applied like what they request in the placement local.
sed "s/a2p-placement-local\$/a2p-placement-$name/; s/placement local,/placement $name,/; s,capacity/argocd/local\>,capacity/$module/$name," \
  platform/apps/a2p-placement-local.yaml >"platform/apps/a2p-placement-$name.yaml"
sed -i "0,/^  # For each chart of platform/s|^  # For each chart of platform/|  parent.a2p-placement-$name: a2p-$name http://gitlab.gitlab.svc/root/a2p.git $commit object-storage-$cloud access-$cloud\n&|" "$applications"
grep -q "^  parent\.a2p-placement-$name: " "$applications" || fail "$applications has no longer the line before which a placement goes"
if [ "$cloud" = gcp ]; then
  # How the provider's own token becomes a2p-crossplane: terraform/bootstrap/gcp has the same document as its output.
  cat >>platform/gcp-provider/places.yaml <<YAML
  $name.json: |
    {
      "type": "external_account",
      "audience": "//iam.googleapis.com/projects/$number/locations/global/workloadIdentityPools/a2p-crossplane/providers/cluster",
      "subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
      "token_url": "https://sts.googleapis.com/v1/token",
      "service_account_impersonation_url": "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/a2p-crossplane@$account.iam.gserviceaccount.com:generateAccessToken",
      "credential_source": {"file": "/var/run/a2p/gcp/token"}
    }
YAML
fi
mkdir -p "capacity/$module/$name"
cat >"capacity/$module/$name/README.md" <<MD
# Requested in the placement $name

\`a2p serve\` writes here, through merge requests: one file per Capacity, \`<kind>/<name>.json\`, an Argo CD
Application that installs the chart \`platform/<kind>-$cloud/\`. Do not edit them by hand: a file that goes away
is $gone. The Application
[\`a2p-placement-$name\`](../../../platform/apps/a2p-placement-$name.yaml) applies them.
MD
echo "the placement $name is written: review it with git status, commit it, and declare it in the configuration of a2p"
