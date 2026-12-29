#!/usr/bin/env bash
# a2p's PostgreSQL in the kind cluster (platform/a2p-database/), which scripts/platform.sh up installs.
#
#   scripts/database.sh setup   make the roles and the database `a2p`, migrate it, and write, in
#                               ~/.config/a2p/database/, the connection strings server.url (a2p
#                               serve) and admin.url (the administrator `operator`). Again: the
#                               passwords of these files and every record stay. With the logins of
#                               the pods, in Secrets: a2p/a2p-database, a2p-database/a2p-migration
#                               and a2p-database/a2p-backup
#   scripts/database.sh logins   the same, without the migration. With $A2P_DATABASE the pods get that database
#   scripts/database.sh admin NAME   make the administrator NAME, or give it a new password, and
#                               write admin-NAME.url (admin.url for `operator`)
#   scripts/database.sh create NAME   make one more database, migrated, with the same roles, and
#                               write the two connection strings in ~/.config/a2p/database/NAME/
#   scripts/database.sh drop NAME   remove it with its files, or one that a restore replaced;
#                               never `a2p`
#   scripts/database.sh backup FILE   write a copy of the database to FILE, while servers work
#   scripts/database.sh fetch FILE [COPY]   write a copy that the cluster made by itself, every night, to
#                               FILE (platform/a2p-database/backup.yaml): the latest, or the one named COPY
#   scripts/database.sh restore FILE   replace the database by the copy, and keep the former one as
#                               NAME_before_TIME until it is dropped. Refused while anyone is
#                               connected: stop the servers first
#
# backup, fetch and restore are for the database $A2P_DATABASE, or `a2p`. No password goes to the output
# or a command line: SQL and connection strings go through pipes and private files.
set -euo pipefail
shopt -s inherit_errexit # a failure inside $(...) counts too
umask 077

here="$(cd "$(dirname "$0")" && pwd -P)"
root="$here/.."
dir="${XDG_CONFIG_HOME:-$HOME/.config}/a2p/database"
fail() { echo "database: $*" >&2; exit 1; }
k() { kubectl --context "kind-${KIND_CLUSTER:-a2p}" --namespace a2p-database "$@"; }
in_pod() { k exec -i a2p-database-0 -- "$@"; }

# sql DATABASE [psql options]: runs the SQL of the standard input as the superuser, through the
# pod's socket. PostgreSQL's log would repeat a statement that fails, with its password.
sql() {
  in_pod env 'PGOPTIONS=-c client_min_messages=warning -c log_min_error_statement=panic' \
    psql --quiet --no-psqlrc --set ON_ERROR_STOP=1 --username postgres --dbname "$@" || return 1
}

# Names go into SQL, file names and connection strings.
check_name() {
  [[ "$1" =~ ^[a-z][a-z0-9_-]{0,62}$ ]] || fail "'$1' is not a name: a lowercase letter, then up to 62 of a-z, 0-9, _ and -"
}
check_database() {
  check_name "$1"
  case "$1" in postgres | template[01]) fail "$1 belongs to PostgreSQL" ;; esac
}
# PostgreSQL cuts a name at 63 characters: with a longer one, NAME_before_TIME would be another's.
check_replaceable() {
  check_database "$1"
  [ ${#1} -le 41 ] || fail "'$1' is longer than 41 characters"
}

# Prints the database's name, or nothing. Not inside a test: a call that failed is not "none".
find_database() { echo "SELECT datname FROM pg_database WHERE datname = '$1'" | sql postgres --tuples-only --no-align; }
oid_of() { echo "SELECT oid FROM pg_database WHERE datname = '$1'" | sql postgres --tuples-only --no-align; }

make_database() {
  echo "SELECT 'CREATE DATABASE \"$1\"' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '$1') \gexec" | sql postgres
  sql "$1" <"$root/internal/store/roles.sql"
  # The login of the scheduled copy (platform/a2p-database/backup.yaml) reads every table and changes none. Not from
  # inside this database, whose owner can have made functions that would get a superuser's rights.
  sql postgres <<SQL
SELECT 'CREATE ROLE a2p_backup' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'a2p_backup') \gexec
GRANT pg_read_all_data TO a2p_backup;
GRANT CONNECT ON DATABASE "$1" TO a2p_backup;
SQL
}

# The password in one of the files setup wrote, or nothing.
password_in() { [ ! -e "$dir/$1" ] || sed -nE 's,^postgres://[^:]+:([0-9a-f]{32})@.*,\1,p' "$dir/$1"; }

# url ROLE PASSWORD DATABASE: the Service is a NodePort, so the node's address answers.
url() {
  local node port
  node="$("$here/gitlab.sh" url)"
  node="${node#http://}"
  port="$(k get service a2p-database -o 'jsonpath={.spec.ports[0].nodePort}')"
  echo "postgres://$1:$2@${node%:*}:$port/$3?sslmode=disable"
}

# secret NAMESPACE NAME ROLE PASSWORD: the connection string for the pods, as the key `url` of a Secret. Server-side: a
# client-side apply would repeat it in an annotation.
secret() {
  printf %s "postgres://$3:$4@a2p-database.a2p-database.svc:5432/${A2P_DATABASE:-a2p}?sslmode=disable" |
    jq -Rs --arg namespace "$1" --arg name "$2" '{apiVersion: "v1", kind: "Secret", metadata: {$namespace, $name}, data: {url: @base64}}' |
    kubectl --context "kind-${KIND_CLUSTER:-a2p}" apply --server-side --force-conflicts --field-manager=a2p -f - >/dev/null
}
# password_of NAME: the one in such a Secret of the database's namespace, or a new one.
password_of() {
  local found
  found="$(k get secret "$1" --ignore-not-found -o json | jq -r '.data.url // empty | @base64d' | sed -nE 's,^postgres://[^:]+:([0-9a-f]{32})@.*,\1,p')"
  echo "${found:-$(openssl rand -hex 16)}"
}

# credential ROLE FILE PASSWORD: gives the role the password, then replaces the file at once, for a
# server that is running.
credential() {
  printf "ALTER ROLE \"%s\" LOGIN PASSWORD '%s';\n" "$1" "$3" | sql postgres
  mkdir -p "$dir"
  url "$1" "$3" a2p >"$dir/$2.new"
  mv -f "$dir/$2.new" "$dir/$2"
  echo "$1: $dir/$2"
}

# administrator NAME
administrator() {
  sql postgres <<SQL
BEGIN;
SELECT 'CREATE ROLE "$1"' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '$1') \gexec
GRANT a2p_admin TO "$1";
COMMIT;
SQL
}

# The database `a2p` with the logins of the people and of the pods.
logins() {
  local password
  check_database "${A2P_DATABASE:-a2p}"
  k rollout status statefulset/a2p-database --timeout=10m >/dev/null || fail "the database does not run: scripts/platform.sh up"
  make_database a2p
  # A session in template1 stops every CREATE DATABASE, and nobody of a2p has work in these two.
  echo 'REVOKE CONNECT, TEMPORARY ON DATABASE postgres, template1 FROM PUBLIC' | sql postgres
  password="$(password_in server.url)"
  password="${password:-$(openssl rand -hex 16)}"
  credential a2p_server server.url "$password"
  secret a2p a2p-database a2p_server "$password"
  password="$(password_in admin.url)"
  administrator operator
  credential operator admin.url "${password:-$(openssl rand -hex 16)}"
  # Of the job that migrates before each delivery, and of the one that saves.
  administrator platform
  password="$(password_of a2p-migration)"
  printf "ALTER ROLE platform LOGIN PASSWORD '%s';\n" "$password" | sql postgres
  secret a2p-database a2p-migration platform "$password"
  password="$(password_of a2p-backup)"
  printf "ALTER ROLE a2p_backup LOGIN PASSWORD '%s';\n" "$password" | sql postgres
  secret a2p-database a2p-backup a2p_backup "$password"
}

# The password of the administrator `operator`.
operator() {
  local password
  password="$(password_in admin.url)"
  [ -n "$password" ] || fail "no password in $dir/admin.url: scripts/database.sh setup"
  echo "$password"
}

# a2p COMMAND DATABASE: `a2p database COMMAND` of this checkout, as the administrator `operator`.
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT
a2p() {
  local password
  password="$(operator)"
  url operator "$password" "$2" >"$tmp"
  (cd "$root" && go run ./cmd/a2p database "$1" --database "$tmp")
}

case "${1:-}" in
  setup)
    logins
    a2p migrate a2p
    ;;
  logins)
    logins
    ;;
  admin)
    name="${2:?usage: scripts/database.sh admin NAME}"
    check_name "$name"
    case "$name" in a2p_* | pg_* | postgres | platform) fail "$name is reserved: no right changed" ;; esac
    file="admin-$name.url"
    [ "$name" != operator ] || file=admin.url
    password="$(openssl rand -hex 16)"
    administrator "$name"
    credential "$name" "$file" "$password"
    ;;
  create)
    name="${2:?usage: scripts/database.sh create NAME}"
    check_replaceable "$name"
    case "$name" in *_restore) fail "a restore would remove $name: choose another name" ;; esac
    password="$(operator)" # before anything is made
    make_database "$name"
    a2p migrate "$name"
    mkdir -p "$dir/$name"
    for role in a2p_server:server.url operator:admin.url; do
      password="$(password_in "${role#*:}")"
      url "${role%:*}" "$password" "$name" >"$dir/$name/${role#*:}"
    done
    echo "$name: $dir/$name/server.url and admin.url"
    ;;
  drop)
    name="${2:?usage: scripts/database.sh drop NAME}"
    check_database "$name"
    [ "$name" != a2p ] || fail "a2p is the database in use: it is never dropped"
    echo "DROP DATABASE IF EXISTS \"$name\"" | sql postgres
    rm -rf "${dir:?}/$name"
    ;;
  backup)
    file="${2:?usage: scripts/database.sh backup FILE}"
    name="${A2P_DATABASE:-a2p}"
    check_database "$name"
    found="$(find_database "$name")"
    if [ -z "$found" ]; then
      [ "$name" = a2p ] || fail "there is no database $name"
      versions="$(in_pod find /var/lib/postgresql -mindepth 1 -maxdepth 1 -name '[0-9]*' </dev/null)"
      [ "$(wc -l <<<"$versions")" = 1 ] || fail "there is no database a2p, but the volume has the data of another version of PostgreSQL too: go back to that version, and save it:"$'\n'"$versions"
      echo "there is no database a2p: nothing to save"
      exit 0
    fi
    rm -f "$file.new"
    in_pod pg_dump --username postgres --format=custom "$name" </dev/null >"$file.new" || fail "$name could not be saved"
    # Read to its end: `kubectl exec` can lose the end of a stream and succeed.
    in_pod pg_restore --file=/dev/null <"$file.new" || fail "the copy of $name is not whole: $file was not written"
    sync "$file.new"
    mv -f "$file.new" "$file"
    echo "the database $name is in $file"
    ;;
  fetch)
    file="${2:?usage: scripts/database.sh fetch FILE [COPY]}"
    name="${A2P_DATABASE:-a2p}"
    check_database "$name"
    k delete pod a2p-fetch --ignore-not-found >/dev/null # of one that was interrupted
    trap 'rm -f "$tmp"; k delete pod a2p-fetch --ignore-not-found --wait=false >/dev/null' EXIT
    # A pod of its own, as the volume belongs to no other one. It ends by itself.
    k create -f - >/dev/null <<'YAML'
apiVersion: v1
kind: Pod
metadata: {name: a2p-fetch}
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  activeDeadlineSeconds: 900
  terminationGracePeriodSeconds: 0
  securityContext: {runAsNonRoot: true, runAsUser: 70, runAsGroup: 70, fsGroup: 70, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: fetch
      image: postgres:18.7-alpine
      imagePullPolicy: IfNotPresent
      command: [sleep, "900"]
      resources: {limits: {memory: 256Mi}}
      securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
      volumeMounts: [{name: backups, mountPath: /backups, readOnly: true}]
  volumes: [{name: backups, persistentVolumeClaim: {claimName: a2p-backups}}]
YAML
    k wait --for=condition=Ready pod/a2p-fetch --timeout=2m >/dev/null
    copies="$(k exec a2p-fetch -- find /backups -name "$name-2*.dump" | sed 's,.*/,,' | sort)"
    [ -n "$copies" ] || fail "the cluster made no copy of $name yet"
    copy="${3:-$(tail -n 1 <<<"$copies")}"
    grep -qxF -- "$copy" <<<"$copies" || fail "there is no copy $copy. The cluster has:"$'\n'"$copies"
    k exec a2p-fetch -- cat "/backups/$copy" >"$file.new"
    # Read to its end, as above. Not in the database's pod, which may be what is lost.
    k exec -i a2p-fetch -- pg_restore --file=/dev/null <"$file.new" || fail "what came of $copy is not whole: $file was not written"
    mv -f "$file.new" "$file"
    echo "$copy is in $file. The cluster has:"
    echo "$copies"
    ;;
  restore)
    file="${2:?usage: scripts/database.sh restore FILE}"
    name="${A2P_DATABASE:-a2p}"
    check_replaceable "$name"
    [ -f "$file" ] && [ -r "$file" ] || fail "cannot read $file"
    found="$(find_database "$name")"
    [ -n "$found" ] || fail "there is no database $name to replace: scripts/database.sh setup, or create"
    clients="$(echo "SELECT DISTINCT usename || ' (' || application_name || ')' FROM pg_stat_activity
      WHERE datname = '$name' AND backend_type = 'client backend'" | sql postgres --tuples-only --no-align)"
    [ -z "$clients" ] || fail "nothing was restored: these are connected to $name, stop them first:"$'\n'"$clients"
    # What an interrupted restore left, with the sessions it may still have.
    echo "DROP DATABASE IF EXISTS \"${name}_restore\" WITH (FORCE)" | sql postgres
    make_database "${name}_restore"
    copy="$(oid_of "${name}_restore")"
    # Not what a role can add outside a2p's tables, as the server's can: it would stop a restore.
    contents="$(in_pod pg_restore --list --schema=public <"$file" | sed -E '/^[0-9]+; [0-9]+ [0-9]+ DEFAULT ACL /d')" ||
      fail "$file could not be restored: $name is unchanged"
    # Not as the superuser: a restore calls the functions that the copy's tables name. What an
    # administrator made in their own name goes to a2p_admin.
    # shellcheck disable=SC2016 # the pod's shell expands them
    in_pod bash -c 'pg_restore --use-list=<(echo "$1") --no-owner --username operator --role a2p_admin --dbname "$2" --single-transaction' \
      - "$contents" "${name}_restore" <"$file" || fail "$file could not be restored: $name is unchanged"
    # Before the renames: the copy can be older than this program, and $name works at every moment.
    a2p migrate "${name}_restore"
    former="${name}_before_$(date -u +%Y%m%d%H%M%S)"
    # A restore that was stopped after its renames, within this second, left that name.
    while [ -n "$(oid_of "$former")" ]; do
      sleep 1
      former="${name}_before_$(date -u +%Y%m%d%H%M%S)"
    done
    # PostgreSQL refuses to rename a database that someone uses.
    if ! sql postgres <<SQL; then
BEGIN;
ALTER DATABASE "$name" RENAME TO "$former";
ALTER DATABASE "${name}_restore" RENAME TO "$name";
DO \$\$ BEGIN
  IF (SELECT oid FROM pg_database WHERE datname = '$name') <> $copy THEN
    RAISE EXCEPTION 'another restore of $name replaced this one';
  END IF;
END \$\$;
COMMIT;
SQL
      # The connection can be lost after the commit.
      now="$(oid_of "$name")" || fail "the connection was lost: if there is a database $former, $name is restored; else it is unchanged"
      [ "$now" = "$copy" ] || fail "$name could not be replaced and is unchanged"
    fi
    echo "$name is restored from $file; the former one is $former, until: scripts/database.sh drop $former"
    a2p status "$name"
    ;;
  *)
    sed -n '2,26p' "$0" | sed 's/^# \{0,1\}//'
    exit 2
    ;;
esac
