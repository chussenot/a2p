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
# No secret goes to the output or a command line. `mise run serve` starts the server.
set -euo pipefail
[ "${1:-}" = setup ] || { sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }

umask 077
dir="${A2P_SERVE_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/a2p/serve}"
mkdir -p "$dir"
dir="$(cd "$dir" && pwd)" # the configuration names its files by absolute path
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
if [ -z "${A2P_DATABASE:-}" ]; then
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

# The account belongs to the project, so its name has the project's number: another
# project root/a2p, after this one was renamed, gets an account of its own.
username="a2p-server-$project"
account() { api "projects/$project/service_accounts?per_page=100" | jq --arg name "$username" '.[] | select(.username == $name).id'; }
user="$(account)"
if [ -z "$user" ]; then
  api "projects/$project/service_accounts" --data name=a2p-server --data "username=$username" >/dev/null
  user="$(account)"
fi
if api "projects/$project/members/$user" >/dev/null 2>&1; then
  api "projects/$project/members/$user" --request PUT --data access_level=30 >/dev/null
else
  api "projects/$project/members" --data "user_id=$user" --data access_level=30 >/dev/null
fi

# Former setups exempted their accounts from GitLab's limit on searches. The server makes none
# any more. The other accounts on the list stay.
allowed="$(api application/settings | jq -c '(.search_rate_limit_allowlist_raw | split("\n")) as $now |
  [$now[] | select(test("^a2p-server-[0-9]+\\s*$") | not)] as $kept |
  if $kept == $now then empty else {search_rate_limit_allowlist_raw: ($kept | join("\n"))} end')"
if [ -n "$allowed" ]; then
  api application/settings --request PUT --header 'Content-Type: application/json' --data "$allowed" >/dev/null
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

request="$(jq -nc --argjson project "$project" '{name: "a2p serve", expires_at: (now + 30 * 86400 | strftime("%F")),
  granular_scopes: [{access: "selected_memberships", project_ids: [$project], permissions: [
    "read_repository", "read_commit", "create_commit", "read_merge_request", "create_merge_request",
    "read_pipeline", "read_job", "read_job_artifact"]}]}')"
made="$(api "users/$user/personal_access_tokens" --header 'Content-Type: application/json' --data "$request")"
jq -r '.token // empty' <<<"$made" | keep gitlab-token
jq -r .expires_at <<<"$made" | keep gitlab-token-expires
# The new one is in place: revoke those earlier runs made, and no other.
api "personal_access_tokens?user_id=$user&state=active&per_page=100" |
  jq --argjson new "$(jq .id <<<"$made")" '.[] | select(.name == "a2p serve" and .id != $new).id' |
  while read -r old; do api "personal_access_tokens/$old" --request DELETE; done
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
