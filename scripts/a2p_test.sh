#!/usr/bin/env bash
# Self-test of scripts/a2p.sh cluster, with stand-ins for GitLab and the cluster: which credentials are made, which
# stay, and that none is shown. What they are worth is tried on the cluster (scripts/e2e.py).
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "a2p_test: $*" >&2; [ ! -s "$tmp/out" ] || sed 's/^/  /' "$tmp/out" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts" "$tmp/bin" "$tmp/secrets" "$tmp/tokens" "$tmp/accounts" "$tmp/members"
cp scripts/a2p.sh "$tmp/scripts/"
KUBECTL="$(mise which kubectl 2>/dev/null || command -v kubectl)" # not mise's shim, which works only in the repository
export KUBECTL T="$tmp"
# GitLab: the accounts, their roles and their tokens are files.
cat >"$tmp/scripts/gitlab.sh" <<'SH'
#!/bin/bash
echo "gitlab.sh $*" >>"$T/calls"
data() { tr ' ' '\n' <<<"$rest" | sed -n "s/^$1=//p"; }
number="$(grep -oE '[0-9]+$' <<<"${2:-}")"
rest="${*:3}"
case "$*" in
  url) echo "http://$(cat "$T/node"):30080" ;;
  token) ;;
  "api projects/root%2Fa2p") echo '{"id": 7}' ;;
  "api projects/7/protected_branches/"*) echo '{"push_access_levels": [{"access_level": 40}], "merge_access_levels": [{"access_level": 40}]}' ;;
  "api application/settings") echo '{"search_rate_limit_allowlist_raw": ""}' ;;
  "api projects/7/service_accounts?per_page=100") cat "$T"/accounts/* 2>/dev/null | jq -s . ;;
  "api projects/7/service_accounts "*)
    id=$((30 + $(ls "$T/accounts" | wc -l) + 1)); jq -n --argjson id $id --arg username "$(data username)" '{$id, $username}' | tee "$T/accounts/$id" ;;
  "api projects/7/members/"*" --request PUT "*) data access_level >"$T/members/$(basename "$2")" ;;
  "api projects/7/members/"*) cat "$T/members/$number" 2>/dev/null || exit 22 ;;
  "api projects/7/members "*) data access_level >"$T/members/$(data user_id)" ;;
  "api users/"*"/personal_access_tokens "*)
    id=$(($(cat "$T/last") + 1)); echo $id >"$T/last"
    jq -c --argjson id $id --argjson user "$(cut -d/ -f2 <<<"$2")" '{id: $id, user_id: $user, active: true, name, expires_at, granular_scopes}' <<<"${*: -1}" >"$T/tokens/$id"
    jq -c --arg token "glpat-secret-$id" '. + {$token}' "$T/tokens/$id" ;;
  *"--request DELETE") rm "$T/tokens/$number" ;;
  "api personal_access_tokens/"*) cat "$T/tokens/$number" 2>/dev/null || exit 22 ;;
  "api personal_access_tokens?user_id="*) cat "$T"/tokens/* | jq -s --argjson user "$(grep -oE 'user_id=[0-9]+' <<<"$2" | cut -d= -f2)" 'map(select(.user_id == $user))' ;;
  *) echo "gitlab.sh does not know: $*" >&2; exit 9 ;;
esac
SH
cat >"$tmp/scripts/database.sh" <<'SH'
#!/bin/bash
echo "database.sh $*" >>"$T/calls"
SH
cat >"$tmp/bin/kubectl" <<'SH'
#!/bin/bash
echo "kubectl $*" >>"$T/calls"
[ "$1 $2" = "--context kind-a2p" ] || exit 9
shift 2
case "$*" in
  "-n a2p get serviceaccount server") echo found ;;
  "-n a2p get secret "*" --ignore-not-found -o json") cat "$T/secrets/$5" 2>/dev/null; exit 0 ;;
  "-n a2p create secret tls "*" --dry-run=client "*) exec "$KUBECTL" --kubeconfig /dev/null "$@" ;;
  "apply --server-side "*) made="$(cat)"; echo "$made" >"$T/secrets/$(jq -r 'select(.kind == "Secret" and .metadata.namespace == "a2p").metadata.name' <<<"$made")" ;;
  "-n a2p get deployment a2p-server "*) echo deployment.apps/a2p-server ;;
  "-n a2p rollout restart deployment.apps/a2p-server") ;;
  *) echo "kubectl does not know: $*" >&2; exit 9 ;;
esac
SH
chmod +x "$tmp/bin/"* "$tmp/scripts/"*
echo 0 >"$tmp/last"
echo 192.0.2.1 >"$tmp/node"
touch "$tmp/out"
cluster() { : >"$tmp/calls"; PATH="$tmp/bin:$PATH" XDG_CONFIG_HOME="$tmp/config" "$tmp/scripts/a2p.sh" cluster >"$tmp/out" 2>&1; cat "$tmp/calls" "$tmp/out" >>"$tmp/seen"; }
in_secret() { jq -r --arg key "$2" '.data[$key] | @base64d' "$tmp/secrets/$1"; }
# state: the number of each token, and the certificate.
state() { echo "$(in_secret a2p-gitlab id) $(in_secret a2p-renewer id) $(in_secret a2p-certificate tls.crt | sha256sum | cut -c1-8)"; }

cluster || fail "cluster"
day="$(date -u -d '+30 days' +%F)"
[ "$(for key in token expires user id; do in_secret a2p-gitlab $key; done | paste -sd ' ')" = "glpat-secret-1 $day 31 1" ] || fail "a2p-gitlab is not the token of the server, with its day and numbers"
[ "$(for key in token expires user id; do in_secret a2p-renewer $key; done | paste -sd ' ')" = "glpat-secret-2 $day 32 2" ] || fail "a2p-renewer is not the token of the renewal, with its day and numbers"
[ "$(jq -r .username "$tmp/accounts/31" "$tmp/accounts/32" | paste -sd ' ') $(cat "$tmp/members/31" "$tmp/members/32" | paste -sd ' ')" = "a2p-server-7 a2p-renewer-7 30 40" ] ||
  fail "the accounts are not a Developer and, to rotate tokens, a Maintainer"
[ "$(jq -c '.granular_scopes' "$tmp/tokens/2")" = '[{"access":"selected_memberships","project_ids":[7],"permissions":["rotate_service_account_personal_access_token"]}]' ] ||
  fail "the token of the renewal can do more than rotate tokens of this project"
if jq -e '.granular_scopes[].permissions[] | select(test("token|service_account"))' "$tmp/tokens/1" >/dev/null; then fail "the server's token can make tokens"; fi
in_secret a2p-certificate tls.crt | openssl x509 -noout -checkip 192.0.2.1 | grep -c "does match" >/dev/null || fail "the certificate is not for the node"
grep -qx 'database.sh logins' "$tmp/calls" || fail "the logins of the database were not made"

# Again: what works stays, and so does the token of a server on this machine.
echo '{"id": 90, "user_id": 31, "active": true, "name": "a2p serve", "expires_at": "2099-01-01"}' >"$tmp/tokens/90"
before="$(state)"
cluster && [ "$(state)" = "$before" ] || fail "a second run replaced what works"
if grep -q 'rollout restart' "$tmp/calls"; then fail "the servers were started again for nothing"; fi

# What the job had no time to renew, was revoked, or belongs to another project's account: another one, and the former goes.
jq -c --arg day "$(date -u -d '+7 days' +%F)" '.expires_at = $day' "$tmp/tokens/1" >"$tmp/soon"
mv "$tmp/soon" "$tmp/tokens/1"
cluster && [ "$(in_secret a2p-gitlab token)/$(ls "$tmp/tokens" | paste -sd ' ')" = "glpat-secret-3/2 3 90" ] || fail "a token that ends in a week: $(ls "$tmp/tokens")"
rm "$tmp/tokens/2"
cluster && [ "$(in_secret a2p-renewer token)/$(ls "$tmp/tokens" | paste -sd ' ')" = "glpat-secret-4/3 4 90" ] || fail "a token that was revoked"
jq '.data.user = ("30" | @base64)' "$tmp/secrets/a2p-gitlab" >"$tmp/other"
mv "$tmp/other" "$tmp/secrets/a2p-gitlab"
cluster && [ "$(in_secret a2p-gitlab user) $(in_secret a2p-gitlab id)" = "31 5" ] || fail "a token of another account was kept"
# The node has another address, as after a restart of this machine: the servers read the new certificate.
before="$(state)"
echo 192.0.2.9 >"$tmp/node"
cluster && [ "$(state | cut -d' ' -f1,2)" = "$(cut -d' ' -f1,2 <<<"$before")" ] && [ "$(state)" != "$before" ] || fail "the certificate is for the former address"
grep -q 'rollout restart deployment.apps/a2p-server' "$tmp/calls" || fail "the servers keep the former certificate"

if grep -q 'glpat-\|PRIVATE KEY' "$tmp/seen"; then fail "a credential is on a command line or in the output"; fi
[ ! -e "$tmp/config" ] || fail "it wrote on this machine: $(find "$tmp/config")"
echo "a2p_test: ok"
