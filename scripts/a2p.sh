#!/usr/bin/env bash
# What `a2p serve` needs to run against the kind cluster and its GitLab.
#
#   scripts/a2p.sh setup   make, in ~/.config/a2p/serve/ (or $A2P_SERVE_DIR):
#                            gitlab-token       of a GitLab account of its own, Developer of
#                                               root/a2p, limited to what the server calls
#                            kubernetes-token   of the service account a2p/server
#                            kubernetes-ca.crt  the cluster's certificate authority
#                            tls.crt, tls.key   a self-signed certificate for this machine
#                            config.json        a configuration
#                            alice.token        the token of an example agent
#
# It sets the database up too (scripts/database.sh), and records the agent `alice` in it when it
# has none. $A2P_DATABASE names another database than `a2p`.
#
# Both upstream tokens last 30 days. Run it again to replace them: the previous GitLab
# tokens are revoked, and an existing certificate, configuration or agent is left as it is.
#
#   scripts/a2p.sh cluster   what the servers in the cluster need (platform/a2p-server/) and git does
#                          not have, as Secrets of the namespace a2p:
#                            a2p-database      the server's login (scripts/database.sh logins)
#                            a2p-gitlab        a token as above, of its own
#                            a2p-renewer       the token of the job that renews both, which can do
#                                              nothing else
#                            a2p-certificate   a self-signed certificate for the node's address
#                          One that works stays: scripts/platform.sh up runs this each time
#
# No secret goes to the output or a command line. `mise run serve` starts the server on this machine.
set -euo pipefail
case "${1:-}" in setup | cluster) ;; *) sed -n '2,28p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;; esac

umask 077
if [ "$1" = setup ]; then
  dir="${A2P_SERVE_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/a2p/serve}"
  mkdir -p "$dir"
  dir="$(cd "$dir" && pwd)" # the configuration names its files by absolute path
fi
cd "$(dirname "$0")/.."
k() { kubectl --context "kind-${KIND_CLUSTER:-a2p}" "$@"; }
api() { scripts/gitlab.sh api "$@"; }
fail() { echo "a2p: $*" >&2; exit 1; }
# keep FILE: the standard input replaces the file at once, for a server that is running.
keep() {
  cat >"$dir/$1.new"
  [ -s "$dir/$1.new" ] || fail "nothing to write to $dir/$1"
  mv -f "$dir/$1.new" "$dir/$1"
}

k -n a2p get serviceaccount server >/dev/null || fail "platform/a2p/ is not in the cluster: scripts/platform.sh up"
database="${XDG_CONFIG_HOME:-$HOME/.config}/a2p/database"
if [ "$1" = cluster ]; then
  scripts/database.sh logins >/dev/null
elif [ -z "${A2P_DATABASE:-}" ]; then
  scripts/database.sh setup
else
  scripts/database.sh create "$A2P_DATABASE"
  database="$database/$A2P_DATABASE"
fi
scripts/gitlab.sh token >/dev/null
project="$(api projects/root%2Fa2p | jq .id)" || fail "GitLab has no project root/a2p: scripts/gitlab.sh push"
# A Developer is limited only as long as these are.
for branch in main pipelines; do
  api "projects/$project/protected_branches/$branch" |
    jq -e 'all(.push_access_levels[], .merge_access_levels[]; .access_level == 0 or .access_level >= 40)' >/dev/null ||
    fail "$branch of root/a2p accepts pushes or merges from less than a Maintainer: scripts/gitlab.sh project, or protect it in GitLab"
done

# account NAME LEVEL: the number of an account of the project with that role. Its username has the project's number:
# another project root/a2p, after this one was renamed, gets an account of its own.
account() {
  local found
  number_of() { api "projects/$project/service_accounts?per_page=100" | jq --arg name "$1-$project" '.[] | select(.username == $name).id'; }
  found="$(number_of "$1")"
  if [ -z "$found" ]; then
    api "projects/$project/service_accounts" --data "name=$1" --data "username=$1-$project" >/dev/null
    found="$(number_of "$1")"
  fi
  if api "projects/$project/members/$found" >/dev/null 2>&1; then
    api "projects/$project/members/$found" --request PUT --data "access_level=$2" >/dev/null
  else
    api "projects/$project/members" --data "user_id=$found" --data "access_level=$2" >/dev/null
  fi
  echo "$found"
}
# token USER NAME PERMISSION...: GitLab's answer with a new one, for 30 days and this project.
token() {
  local request
  request="$(jq -nc --argjson project "$project" '{name: $ARGS.positional[0], expires_at: (now + 30 * 86400 | strftime("%F")),
    granular_scopes: [{access: "selected_memberships", project_ids: [$project], permissions: $ARGS.positional[1:]}]}' --args "${@:2}")"
  api "users/$1/personal_access_tokens" --header 'Content-Type: application/json' --data "$request"
}
# revoke_former USER NAME NUMBER: those that earlier runs made with this name, and no other.
revoke_former() {
  local old
  api "personal_access_tokens?user_id=$1&state=active&per_page=100" |
    jq --arg name "$2" --argjson new "$3" '.[] | select(.name == $name and .id != $new).id' |
    while read -r old; do api "personal_access_tokens/$old" --request DELETE; done
}
username="a2p-server-$project"
user="$(account a2p-server 30)"
rights=(read_repository read_commit create_commit read_merge_request create_merge_request read_pipeline read_job read_job_artifact)

# Former setups exempted their accounts from GitLab's limit on searches. The server makes none
# any more. The other accounts on the list stay.
allowed="$(api application/settings | jq -c '(.search_rate_limit_allowlist_raw | split("\n")) as $now |
  [$now[] | select(test("^a2p-server-[0-9]+\\s*$") | not)] as $kept |
  if $kept == $now then empty else {search_rate_limit_allowlist_raw: ($kept | join("\n"))} end')"
if [ -n "$allowed" ]; then
  api application/settings --request PUT --header 'Content-Type: application/json' --data "$allowed" >/dev/null
fi

# in_secret SECRET USER NAME PERMISSION...: a token in a Secret with the day it ends, its number and its account's, as
# cmd/a2p-renew reads them. One that works and that the job has time to renew stays.
in_secret() {
  local id made
  id="$(k -n a2p get secret "$1" --ignore-not-found -o json | jq -r --arg user "$2" '(.data // {}) | map_values(@base64d) | select(.user == $user) | .id // empty')"
  if [[ "$id" =~ ^[0-9]+$ ]] && api "personal_access_tokens/$id" 2>/dev/null |
    jq -e --argjson user "$2" '.active and .user_id == $user and (.expires_at + "T00:00:00Z" | fromdate) > now + 8 * 86400' >/dev/null; then
    echo "$1: unchanged"
    return
  fi
  made="$(token "${@:2}")"
  # Server-side: a client-side apply would repeat the token in an annotation.
  jq --arg name "$1" --arg user "$2" '{apiVersion: "v1", kind: "Secret", metadata: {$name, namespace: "a2p"},
    data: ({token, expires: .expires_at, id: (.id | tostring), $user} | map_values(@base64))}' <<<"$made" |
    k apply --server-side --force-conflicts --field-manager=a2p -f - >/dev/null
  revoke_former "$2" "$3" "$(jq .id <<<"$made")"
  echo "$1: a new token, until $(jq -r .expires_at <<<"$made")"
}
if [ "$1" = cluster ]; then
  in_secret a2p-gitlab "$user" "a2p in the cluster" "${rights[@]}"
  # A Maintainer, whom GitLab asks for to rotate the token of an account; the token can do that and nothing else.
  in_secret a2p-renewer "$(account a2p-renewer 40)" "a2p-renew" rotate_service_account_personal_access_token
  node="$(scripts/gitlab.sh url)"
  node="${node#http://}"
  node="${node%:*}"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  k -n a2p get secret a2p-certificate --ignore-not-found -o json | jq -r '.data["tls.crt"] // empty | @base64d' >"$tmp/tls.crt"
  if openssl x509 -in "$tmp/tls.crt" -noout -checkend $((30 * 86400)) >/dev/null 2>&1 &&
    [[ "$(openssl x509 -in "$tmp/tls.crt" -noout -checkip "$node")" == *"does match certificate"* ]]; then
    echo "a2p-certificate: unchanged"
  else
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 365 -subj /CN=a2p-server \
      -addext "subjectAltName=IP:$node,DNS:a2p-server.a2p.svc" -addext 'keyUsage=critical,digitalSignature,keyCertSign' \
      -keyout "$tmp/tls.key" -out "$tmp/tls.crt" 2>/dev/null
    k -n a2p create secret tls a2p-certificate --cert "$tmp/tls.crt" --key "$tmp/tls.key" --dry-run=client -o json |
      k apply --server-side --force-conflicts --field-manager=a2p -f - >/dev/null
    # A server reads its certificate at its start.
    k -n a2p get deployment a2p-server --ignore-not-found -o name | while read -r server; do k -n a2p rollout restart "$server" >/dev/null; done
    echo "a2p-certificate: a new one, for $node and a2p-server.a2p.svc, valid a year"
  fi
  exit
fi

upstreams="$(jq -n --arg gitlab "$(scripts/gitlab.sh url)" --argjson project "$project" --arg username "$username" \
  --arg kubernetes "$(k config view --minify -o jsonpath='{.clusters[0].cluster.server}')" \
  --arg database "$database/server.url" \
  '{gitlab: {url: $gitlab, project_id: $project, username: $username}, kubernetes: {url: $kubernetes}, database: {url_file: $database}}')"
if [ -e "$dir/config.json" ]; then
  # The file is the owner's: say what no longer agrees with the cluster, and leave it.
  stale="$(jq -r --argjson now "$upstreams" '. as $file | $now | paths(scalars) as $p |
    select(getpath($p) != ($file | getpath($p))) | "\($p | join(".")): \($file | getpath($p)), now \(getpath($p))"' "$dir/config.json")"
  if [ -n "$stale" ]; then printf '%s differs from the cluster:\n%s\n' "$dir/config.json" "$stale" >&2; fi
  case "$stale" in
    *gitlab.project_id* | *gitlab.username*) fail "it is for another project, so no token was replaced: correct it, or use another A2P_SERVE_DIR" ;;
  esac
fi

made="$(token "$user" "a2p serve" "${rights[@]}")"
jq -r '.token // empty' <<<"$made" | keep gitlab-token
jq -r .expires_at <<<"$made" | keep gitlab-token-expires
revoke_former "$user" "a2p serve" "$(jq .id <<<"$made")"
k -n a2p create token server --duration=720h | keep kubernetes-token
k config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d | keep kubernetes-ca.crt
echo "tokens: new ones in $dir, for $username and a2p/server, valid 30 days"

if [ -e "$dir/tls.crt" ]; then
  echo "certificate: $dir/tls.crt, unchanged"
else
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 365 -subj /CN=localhost \
    -addext 'subjectAltName=IP:127.0.0.1,DNS:localhost' -addext 'keyUsage=critical,digitalSignature,keyCertSign' \
    -keyout "$dir/tls.key" -out "$dir/tls.crt" 2>/dev/null
  echo "certificate: $dir/tls.crt, for 127.0.0.1 and localhost, valid a year"
fi

if [ -e "$dir/config.json" ]; then
  echo "configuration: $dir/config.json, unchanged"
else
  jq --arg dir "$dir" '{
    listen: "127.0.0.1:8443", public_url: "https://127.0.0.1:8443", metrics_listen: "127.0.0.1:9443",
    tls: {certificate_file: "\($dir)/tls.crt", key_file: "\($dir)/tls.key"},
    gitlab: (.gitlab + {token_file: "\($dir)/gitlab-token", token_expires_file: "\($dir)/gitlab-token-expires"}),
    kubernetes: (.kubernetes + {ca_file: "\($dir)/kubernetes-ca.crt", token_file: "\($dir)/kubernetes-token"}),
    database: .database, log_level: "info",
    offerings: [{kind: "namespace", module: "terraform", placements: ["local"], settings: {root_module: 1}}]}' <<<"$upstreams" | keep config.json
  echo "configuration: $dir/config.json"
fi

a2p() { go run ./cmd/a2p "$@" --database "$database/admin.url"; }
agents="$(a2p agent list --json)"
if jq -e 'has("agents")' "$dir/config.json" >/dev/null; then
  # From before the registry. Their tokens keep working once they are imported.
  echo "agents: still in $dir/config.json, which the server refuses. Record them, then remove them from the file:" >&2
  echo "  go run ./cmd/a2p agent import --config $dir/config.json --database $database/admin.url" >&2
elif [ -n "$agents" ]; then
  echo "agents: $(jq -r .name <<<"$agents" | paste -sd ' '), unchanged"
else
  a2p agent create --name alice --owner "$(id -un)" --profile https://alice.example/ucp-profile.json --policy /dev/stdin \
    <<<'{"kinds": {"namespace": {"max": {"cpu_millicores": 1000}}}}' | keep alice.token
  echo "agents: alice, an example, whose bearer token is in $dir/alice.token"
  echo "  its profile is a placeholder: a2p agent update alice --profile ADDRESS, the https address of the agent's own UCP profile"
fi
echo "start the server: mise run serve"
