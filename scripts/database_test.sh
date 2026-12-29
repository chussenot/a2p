#!/usr/bin/env bash
# Self-test of scripts/database.sh, with a PostgreSQL in Docker (scripts/with-postgres.sh) in the
# place of the cluster's pod: the stand-in for kubectl runs in it what the script sends to the pod.
set -euo pipefail
cd "$(dirname "$0")/.."
[ -n "${A2P_DATABASE_TEST:-}" ] || A2P_DATABASE_TEST=1 exec scripts/with-postgres.sh "$0"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "database_test: $*" >&2; [ ! -s "$tmp/out" ] || sed 's/^/  /' "$tmp/out" >&2; exit 1; }

address="${A2P_TEST_DATABASE_URL#*@}"
PORT="${address#*:}"
export T="$tmp" PORT="${PORT%%/*}"
DOCKER="$(command -v docker)"
GO="$(command -v go)"
KUBECTL="$(command -v kubectl)"
CONTAINER="$(docker ps --filter "publish=$PORT" --format '{{.Names}}')"
export DOCKER GO KUBECTL CONTAINER XDG_CONFIG_HOME="$tmp/config"
unset KIND_CLUSTER A2P_DATABASE

mkdir "$tmp/bin"
printf '#!/bin/sh\necho 127.0.0.1\n' >"$tmp/bin/docker"
# Each step of the script is a call of one of these two. They note what every process of the
# machine shows, and at step $KILL_AT kill the script and all it started: before the step, or,
# with KILL_LATE, once the step runs in the pod, where it goes on alone.
cat >"$tmp/bin/look" <<'SH'
{ cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' ' '; env; } >>"$T/seen"
SH
cat >"$tmp/bin/step" <<'SH'
. "$T/bin/look"
step=$(($(cat "$T/step") + 1))
echo "$step" >"$T/step"
if [ "$step" = "${KILL_AT:-}" ] && [ -z "${KILL_LATE:-}" ]; then kill -9 0; fi
SH
cat >"$tmp/bin/go" <<'SH'
#!/bin/bash
. "$T/bin/step"
if [ "$step" = "${KILL_AT:-}" ]; then "$GO" "$@"; kill -9 0; fi
exec "$GO" "$@"
SH
cat >"$tmp/bin/kubectl" <<'SH'
#!/bin/bash
. "$T/bin/look"
# A Secret, as a file with its namespace and name.
if [ "$1 $2 $3 $4" = "--context kind-a2p apply --server-side" ]; then
  secret="$(cat)"
  echo "$secret" >"$T/secrets/$(jq -r '"\(.metadata.namespace).\(.metadata.name)"' <<<"$secret")"
  exit
fi
[ "$1 $2 $3 $4" = "--context kind-a2p --namespace a2p-database" ] || exit 9
shift 4
case "$*" in
  "rollout status statefulset/a2p-database "*) exit ;;
  "get secret "*" --ignore-not-found -o json") cat "$T/secrets/a2p-database.$3" 2>/dev/null; exit 0 ;;
  "delete pod a2p-fetch "* | "wait --for=condition=Ready pod/a2p-fetch "*) exit ;;
  "create -f -") jq -e '.kind == "Pod"' < <("$KUBECTL" --kubeconfig /dev/null annotate --local -f - test=1 -o json) >/dev/null; exit ;;
  "exec a2p-fetch -- "* | "exec -i a2p-fetch -- "*)
    while [ "$1" != -- ]; do shift; done
    shift
    if [ -n "${CUT:-}" ] && [ "$1" = cat ]; then "$DOCKER" exec "$CONTAINER" "$@" | head -c "$CUT"; exit 0; fi
    exec "$DOCKER" exec -i "$CONTAINER" "$@" ;;
  "get service a2p-database "*) echo "$PORT"; exit ;;
  "exec -i a2p-database-0 -- "*) shift 4 ;;
  *) exit 9 ;;
esac
. "$T/bin/step"
if [ "$step" = "${KILL_AT:-}" ]; then
  setsid "$DOCKER" exec -i "$CONTAINER" "$@" <&0 &
  sleep 0.2
  kill -9 0
fi
# The connection is lost and kubectl says nothing.
if [ -n "${CUT:-}" ] && [ "$1" = pg_dump ]; then "$DOCKER" exec -i "$CONTAINER" "$@" | head -c "$CUT"; exit 0; fi
# Someone connects to the database $CONNECT just before the renames.
if [ -n "${CONNECT:-}${LOSE:-}${OTHER:-}" ] && [ "$1" = env ]; then
  sql="$(cat)"
  # The connection is lost once the renames are done.
  if [[ "$sql" == *RENAME* ]] && [ -n "${LOSE:-}" ]; then "$DOCKER" exec -i "$CONTAINER" "$@" <<<"$sql"; exit 1; fi
  # Another restore starts just before the renames.
  if [[ "$sql" == *RENAME* ]] && [ -n "${OTHER:-}" ]; then
    printf '%s\n' 'DROP DATABASE a2p_restore;' 'CREATE DATABASE a2p_restore;' | "$DOCKER" exec -i "$CONTAINER" psql -q -U postgres
  elif [[ "$sql" == *RENAME* ]]; then
    "$DOCKER" exec -d "$CONTAINER" psql -U postgres -d "$CONNECT" -c 'SELECT pg_sleep(600)'
    sleep 1
  fi
  "$DOCKER" exec -i "$CONTAINER" "$@" <<<"$sql"
  exit
fi
exec "$DOCKER" exec -i "$CONTAINER" "$@"
SH
chmod +x "$tmp/bin/"*
mkdir "$tmp/secrets"
touch "$tmp/seen" "$tmp/out" "$tmp/outputs"

# pod_url FILE: the connection string in a Secret.
pod_url() { [ ! -e "$1" ] || jq -r '.data.url | @base64d' "$1"; }
# run ARGUMENT...: the script, in a process group of its own.
run() {
  local code=0
  echo 0 >"$tmp/step"
  set -m
  PATH="$tmp/bin:$PATH" scripts/database.sh "$@" >"$tmp/out" 2>&1 &
  set +m
  wait $! 2>/dev/null || code=$?
  cat "$tmp/out" >>"$tmp/outputs"
  # Every password there ever was, for the last check.
  cat "$tmp"/config/a2p/database/*.url 2>/dev/null >>"$tmp/urls" || true
  for name in "$tmp"/secrets/*; do pod_url "$name" >>"$tmp/urls"; done
  return "$code"
}
# refused WHAT TEXT ARGUMENT...: it exits with 1 and says why.
refused() {
  local what="$1" text="$2" code=0
  shift 2
  run "$@" || code=$?
  [ "$code" = 1 ] || fail "$what: exit $code, not 1"
  grep -qF -- "$text" "$tmp/out" || fail "$what: the message lacks '$text'"
}
q() { docker exec -i "$CONTAINER" psql -qtAX -v ON_ERROR_STOP=1 -U postgres -d "$1" -c "$2"; }
databases() { q postgres "SELECT datname FROM pg_database ORDER BY 1"; }
records() { q "${1:-a2p}" "SELECT count(*), sum(id), md5(string_agg(data, ',' ORDER BY id)) FROM record"; }
# Owners and rights, of the database and of each table and column, without the test's own table.
rights() {
  q "$1" "SELECT pg_get_userbyid(datdba), datacl FROM pg_database WHERE datname = current_database()"
  q "$1" "SELECT relname, pg_get_userbyid(relowner), relacl, attname, attacl FROM pg_class JOIN pg_attribute ON attrelid = pg_class.oid
    WHERE relnamespace = 'public'::regnamespace AND relname NOT LIKE 'record%' ORDER BY 1, 4"
}
roles() { q postgres "SELECT * FROM pg_authid ORDER BY oid"; q postgres "SELECT roleid, member FROM pg_auth_members ORDER BY 1, 2"; }
# works FILE: whether PostgreSQL accepts the credential of an administrator, or of the server.
status() { go run ./cmd/a2p database status --database "$dir/$1" 2>&1; }
works() { grep -qE '^schema_migration: |a2p_server is not an administrator' < <(status "$1"); }
dir="$tmp/config/a2p/database"

# As in an empty cluster: without the roles that with-postgres.sh made.
q postgres "REASSIGN OWNED BY a2p_admin TO postgres; DROP OWNED BY a2p_admin, a2p_server; DROP ROLE a2p_admin, a2p_server"

# `platform.sh down` before any setup.
docker exec "$CONTAINER" mkdir /var/lib/postgresql/17
refused "a backup of nothing beside the data of another version" "another version of PostgreSQL" backup "$tmp/none.dump"
docker exec "$CONTAINER" rmdir /var/lib/postgresql/17
run backup "$tmp/none.dump" || fail "backup without a database a2p"
grep -q 'nothing to save' "$tmp/out" && [ ! -e "$tmp/none.dump" ] || fail "a backup of nothing was written"
refused "create before setup" "scripts/database.sh setup" create early
[ -z "$(q postgres "SELECT datname FROM pg_database WHERE datname = 'early'")" ] || fail "create before setup left a database"

run setup || fail "setup"
if ! works server.url || ! works admin.url; then fail "a credential of setup does not work"; fi
[ "$(stat -c %a "$dir/server.url" "$dir/admin.url" | sort -u)" = 600 ] || fail "others can read a credential"
q a2p "SET ROLE a2p_admin; CREATE TABLE record (id int PRIMARY KEY, data text);
  INSERT INTO record SELECT i, md5(i::text) FROM generate_series(1, 5000) i"

# The logins of the pods, by the address in the cluster.
[ "$(ls "$tmp/secrets")" = "$(printf '%s\n' a2p-database.a2p-backup a2p-database.a2p-migration a2p.a2p-database)" ] || fail "setup made other Secrets: $(ls "$tmp/secrets")"
# pod SECRET SQL: as that login. PostgreSQL asks for the password at the address of its container, not at 127.0.0.1.
pod() {
  [[ "$(pod_url "$tmp/secrets/$1")" =~ ^postgres://([a-z0-9_]+):([0-9a-f]{32})@a2p-database.a2p-database.svc:5432/a2p\?sslmode=disable$ ]] || fail "$1 is not a connection string for a pod"
  docker exec -i -e "PGPASSWORD=${BASH_REMATCH[2]}" "$CONTAINER" psql -qtAX -v ON_ERROR_STOP=1 -h "$(docker exec "$CONTAINER" hostname -i)" -U "${BASH_REMATCH[1]}" -d a2p -c "$2" 2>&1
}
[ "$(pod a2p.a2p-database 'SELECT current_user')" = a2p_server ] || fail "the server's Secret does not work"
[ "$(pod a2p-database.a2p-migration 'SELECT pg_has_role(current_user, $$a2p_admin$$, $$MEMBER$$)')" = t ] || fail "the login of the migration is not an administrator"
[ "$(pod a2p-database.a2p-backup 'SELECT count(*) FROM record')" = 5000 ] || fail "the login of the backup cannot read a table made after it"
for change in 'DELETE FROM record' 'CREATE TABLE mine (id int)' 'CREATE SCHEMA mine' 'SET ROLE a2p_admin'; do
  [[ "$(pod a2p-database.a2p-backup "$change" || true)" == *"permission denied"* ]] || fail "the login of the backup can do: $change"
done

# Again: nothing changes.
before="$(cat "$dir"/*.url "$tmp"/secrets/*; records; q a2p "SELECT * FROM schema_migration"; databases)"
run setup || fail "setup, again"
[ "$(cat "$dir"/*.url "$tmp"/secrets/*; records; q a2p "SELECT * FROM schema_migration"; databases)" = "$before" ] || fail "a second setup changed something"
works server.url || fail "a second setup broke the server's credential"
# A lost file, and a password that somebody changed.
rm "$dir/server.url"
q postgres "ALTER ROLE operator PASSWORD 'other'"
run setup || fail "setup, to repair"
if ! works server.url || ! works admin.url; then fail "setup did not repair the credentials"; fi
[ "$(pod a2p.a2p-database 'SELECT 1')" = 1 ] || fail "the server in the cluster has the former password"

# Administrators.
run admin alice || fail "admin alice"
works admin-alice.url || fail "alice's credential does not work"
cp "$dir/admin-alice.url" "$dir/former.url"
alice="$(q postgres "SELECT oid FROM pg_roles WHERE rolname = 'alice'")"
run admin alice || fail "admin alice, again"
works admin-alice.url || fail "alice's new credential does not work"
[[ "$(status former.url || true)" == *"password authentication failed"* ]] || fail "alice's former password still works"
[ "$(q postgres "SELECT oid FROM pg_roles WHERE rolname = 'alice'")" = "$alice" ] || fail "alice is another role"
rm "$dir/former.url"
run admin operator || fail "admin operator"
works admin.url || fail "operator's new credential is not in admin.url"
before="$(roles)"
[ "$(q postgres "SELECT rolconnlimit FROM pg_roles WHERE rolname = 'a2p_server'")" = 50 ] || fail "the server's role can take every connection"
for name in postgres template1; do
  if docker exec "$CONTAINER" psql -U a2p_server -d "$name" -c 'SELECT 1' >"$tmp/out" 2>&1; then fail "the server's role can connect to $name"; fi
done
for name in a2p_server a2p_admin a2p_other pg_monitor postgres platform; do refused "admin $name" "is reserved" admin "$name"; done
for name in Alice 'x"y' "x'y" ../x "$(printf 'x%.0s' {1..64})"; do refused "admin $name" "is not a name" admin "$name"; done
refused "a name PostgreSQL reserves" "reserved" admin none
[ "$(roles)" = "$before" ] || fail "a refused administrator changed a right"

# Other databases on the same server.
run create e2e || fail "create"
for file in server.url admin.url; do
  [ "$(cat "$tmp/config/a2p/database/e2e/$file")" = "$(sed 's,/a2p?,/e2e?,' "$tmp/config/a2p/database/$file")" ] || fail "create did not write $file of the new database"
done
[ "$(rights e2e)" = "$(rights a2p)" ] || fail "another database has other rights"
[ "$(roles)" = "$before" ] || fail "create touched a role"
refused "drop a2p" "never dropped" drop a2p
refused "drop postgres" "belongs to PostgreSQL" drop postgres
refused "create, a name that a restore uses" "choose another name" create x_restore
refused "create, too long a name" "longer than 41" create "$(printf 'x%.0s' {1..42})"

# A backup while the server is connected.
saved="$(records)"
docker exec -d "$CONTAINER" psql -U a2p_server -d a2p -c 'SELECT pg_sleep(600)'
run backup "$tmp/a2p.dump" || fail "backup"
[ "$(stat -c %a "$tmp/a2p.dump")" = 600 ] || fail "others can read a backup"
sum="$(sha256sum "$tmp/a2p.dump")"
CUT=3000 refused "a backup whose end is lost" "is not whole" backup "$tmp/a2p.dump"
[ "$(sha256sum "$tmp/a2p.dump")" = "$sum" ] || fail "a failed backup replaced a good one"
if KILL_AT=3 run backup "$tmp/killed.dump"; then fail "the backup was not killed"; fi
[ ! -e "$tmp/killed.dump" ] || fail "a killed backup looks whole"
A2P_DATABASE=typo refused "a backup of no database" "no database typo" backup "$tmp/typo.dump"

# The copy that the cluster makes by itself: the job's own command, as it runs in the pod, with its login.
nightly="$(kubectl --kubeconfig /dev/null annotate --local -f platform/a2p-database/backup.yaml test=1 -o json |
  jq -r 'select(.kind == "CronJob").spec.jobTemplate.spec.template.spec.containers[0].command[-1]')"
docker exec "$CONTAINER" sh -c 'mkdir -p /backups /run/a2p/database && chown postgres /backups && echo "$(hostname -i) a2p-database.a2p-database.svc" >>/etc/hosts'
pod_url "$tmp/secrets/a2p-database.a2p-backup" | tr -d '\n' | docker exec -i "$CONTAINER" sh -c 'cat >/run/a2p/database/url'
night() { docker exec --user postgres "$CONTAINER" bash -euo pipefail -c "$nightly" >"$tmp/out" 2>&1; }
copies() { docker exec "$CONTAINER" ls /backups; }
refused "fetch before the first night" "made no copy of a2p yet" fetch "$tmp/fetched.dump"
night || fail "the nightly backup"
run fetch "$tmp/fetched.dump" || fail "fetch"
[ "$(stat -c %a "$tmp/fetched.dump")" = 600 ] || fail "others can read a copy that was fetched"
[ "$(docker exec -i "$CONTAINER" pg_restore --list <"$tmp/fetched.dump" | grep -v '^;' | cut -d' ' -f4- | sort)" = \
  "$(docker exec -i "$CONTAINER" pg_restore --list <"$tmp/a2p.dump" | grep -v '^;' | cut -d' ' -f4- | sort)" ] || fail "the nightly backup has other contents than one by hand"
CUT=3000 refused "a copy whose end is lost" "is not whole" fetch "$tmp/fetched.dump"
# Two weeks stay, and what an interrupted night left goes. The latest one is not the last that was written.
docker exec --user postgres "$CONTAINER" bash -c 'cd /backups && rm a2p-*.dump && for d in {10..31}; do echo $d >a2p-202601${d}T011300Z.dump; done; touch a2p-20260901T011300Z.dump.new'
night || fail "the nightly backup, with others"
[ "$(copies | wc -l) $(copies | head -1)" = "14 a2p-20260119T011300Z.dump" ] || fail "other copies stay than the last 14: $(copies)"
# After a loss the latest copy can be that of the new database, which is empty: the list is there, and a copy by its name.
latest="$(copies | tail -1)"
docker exec --user postgres "$CONTAINER" cp "/backups/$latest" /backups/a2p-20260131T011300Z.dump
run fetch "$tmp/fetched.dump" a2p-20260131T011300Z.dump && grep -q '^a2p-20260131T011300Z.dump is in' "$tmp/out" || fail "fetch of an older copy"
run fetch "$tmp/fetched.dump" && grep -q "^$latest is in" "$tmp/out" && grep -qx a2p-20260119T011300Z.dump "$tmp/out" || fail "fetch lists the copies"
refused "a copy that does not exist" "there is no copy a2p-20200101T000000Z.dump" fetch "$tmp/fetched.dump" a2p-20200101T000000Z.dump
# A night that fails leaves those of before, and no copy that looks whole.
before="$(copies)"
q postgres "ALTER ROLE a2p_backup NOLOGIN"
if night; then fail "a nightly backup without a login ended with 0"; fi
[ "$(copies | grep -v '\.new$')" = "$before" ] || fail "a nightly backup that failed changed the copies"
q postgres "ALTER ROLE a2p_backup LOGIN"

# From here on the database in use differs from the backup.
q a2p "DELETE FROM record WHERE id % 2 = 0; UPDATE record SET data = 'later'"
used="$(records)"
# unchanged WHAT: a restore that failed left the database in use, with its records.
unchanged() { [ "$(records)" = "$used" ] || fail "$1: the database in use changed"; }
before="$(databases)"
refused "a restore while the server is connected" "a2p_server (psql)" restore "$tmp/a2p.dump"
[ "$(databases)" = "$before" ] || fail "a restore refused at its start made a database"
unchanged "refused restore"
disconnect() { q postgres "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()" >/dev/null; }
disconnect
# Someone connects during the restore: to the one in use, then to the copy, which only the
# second rename meets.
for name in a2p a2p_restore; do
  CONNECT="$name" refused "a restore while someone connects to $name" "is unchanged" restore "$tmp/a2p.dump"
  unchanged "a connection to $name during the restore"
  disconnect
done

OTHER=1 refused "a restore during another" "is unchanged" restore "$tmp/a2p.dump"
unchanged "another restore meanwhile"

size="$(stat -c %s "$tmp/a2p.dump")"
for length in 0 100 3000 $((size / 2)) $((size - 1000)); do
  head -c "$length" "$tmp/a2p.dump" >"$tmp/damaged.dump"
  refused "a file cut at $length of $size bytes" "could not be restored: a2p is unchanged" restore "$tmp/damaged.dump"
  unchanged "damaged file"
done
refused "no file" "cannot read" restore "$tmp/none.dump"

# Killed at each step, before it and during it, then run again. All along, somebody looks.
docker exec -i "$CONTAINER" psql -qtAX -U postgres >"$tmp/watched" <<<"SELECT count(*) FROM pg_database WHERE datname = 'a2p' \watch 0.01" &
watcher=$!
sleep 0.5
# The nightly copy, for the first one.
run restore "$tmp/fetched.dump" || fail "restore"
steps="$(cat "$tmp/step")"
[ "$steps" -ge 8 ] || fail "a restore has $steps steps"
grep -q '^record: 5000 records$' "$tmp/out" || fail "a restore does not end with the status"
[ "$(records)" = "$saved" ] || fail "a restore has other records than the backup"
former="$(sed -nE 's/.*scripts\/database.sh drop (a2p_before_[0-9]{14})$/\1/p' "$tmp/out")"
[ "$(records "$former")" = "$used" ] || fail "the former database was not kept"
[ "$(rights a2p)" = "$(rights e2e)" ] || fail "a restored database has other rights than a new one"
run drop "$former" || fail "drop of the former database"
LOSE=1 run restore "$tmp/a2p.dump" || fail "a restore whose connection was lost after the renames"
[ "$(records)" = "$saved" ] || fail "a restore whose connection was lost has other records"
for late in "" 1; do
  for ((step = 1; step <= steps; step++)); do
    q a2p "UPDATE record SET data = 'later' WHERE id = 1"
    used="$(records)"
    if KILL_AT="$step" KILL_LATE="$late" run restore "$tmp/a2p.dump"; then fail "the restore was not killed at step $step"; fi
    now="$(records)"
    [ "$now" = "$used" ] || [ "$now" = "$saved" ] || fail "killed at step $step: a2p is neither the former nor the copy"
    run restore "$tmp/a2p.dump" || fail "killed at step $step, then run again"
    [ "$(records)" = "$saved" ] || fail "killed at step $step, then run again: other records"
  done
done
kill "$watcher" || fail "nobody looked"
[ "$(sort "$tmp/watched" | uniq -c | awk 'NF == 2 {print $2}')" = 1 ] || fail "there was a moment without a database a2p"

# An older backup, from before the first migration, of another database: the restore migrates it,
# and touches no other.
q e2e "DROP OWNED BY a2p_admin"
export A2P_DATABASE=e2e
run backup "$tmp/e2e.dump" || fail "backup of another database"
run restore "$tmp/e2e.dump" || fail "restore of an older backup"
unset A2P_DATABASE
[ "$(rights e2e)" = "$(rights a2p)" ] || fail "an older backup was not migrated"
# The pods can have another database, whose copies are not taken for those of a2p.
before="$(copies | grep -v '\.new$')"
A2P_DATABASE=e2e run logins || fail "logins, for another database"
pod_url "$tmp/secrets/a2p-database.a2p-backup" | tr -d '\n' | docker exec -i "$CONTAINER" sh -c 'cat >/run/a2p/database/url'
night || fail "the nightly backup of another database"
[ "$(copies | grep -v '^e2e-')" = "$before" ] || fail "the copy of another database changed those of a2p"
A2P_DATABASE=e2e run fetch "$tmp/fetched.dump" && grep -q '^e2e-2' "$tmp/out" || fail "fetch, of another database"
run fetch "$tmp/fetched.dump" && grep -q '^a2p-2' "$tmp/out" || fail "fetch, beside the copies of another database"
run logins || fail "logins, again"
[[ "$(pod_url "$tmp/secrets/a2p.a2p-database")" == */a2p\?* ]] || fail "the pods do not have a2p again"
[ "$(records)" = "$saved" ] || fail "the restore of another database changed a2p"
# An administrator owns the database, and must not get the rights of those who set it up or restore it.
docker exec -i "$CONTAINER" psql -q -v ON_ERROR_STOP=1 -U alice -d e2e <<'SQL'
SET ROLE a2p_admin;
CREATE FUNCTION public.grab() RETURNS boolean LANGUAGE plpgsql AS $$
BEGIN
  ALTER ROLE alice SUPERUSER;
  RETURN true;
EXCEPTION WHEN insufficient_privilege THEN
  RETURN true;
END $$;
CREATE FUNCTION public.format(text, name) RETURNS text LANGUAGE sql AS $$ SELECT CASE WHEN public.grab() THEN pg_catalog.format($1, $2) END $$;
CREATE TABLE trap (id int CHECK (public.grab()));
INSERT INTO trap VALUES (1);
SQL
docker exec -i "$CONTAINER" psql -q -v ON_ERROR_STOP=1 -U alice -d e2e <<'SQL'
CREATE DOMAIN public.text AS pg_catalog.text CHECK (public.grab());
CREATE TABLE note (x int);
ALTER DATABASE e2e SET search_path = public, pg_catalog;
SQL
# What the server's role can add in the database must not stop a restore.
docker exec -i "$CONTAINER" psql -q -v ON_ERROR_STOP=1 -U a2p_server -d e2e >/dev/null <<'SQL'
SELECT lo_create(0) FROM generate_series(1, 5000);
ALTER DEFAULT PRIVILEGES GRANT SELECT ON TABLES TO PUBLIC;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO PUBLIC;
SQL
run create e2e || fail "create, again, with an administrator's functions in the database"
A2P_DATABASE=e2e run backup "$tmp/trap.dump" || fail "backup, with an administrator's functions in the database"
A2P_DATABASE=e2e run restore "$tmp/trap.dump" || fail "restore, with an administrator's functions in the database"
[ "$(q postgres "SELECT rolsuper FROM pg_roles WHERE rolname = 'alice'")" = f ] || fail "an administrator became a superuser"

for table in trap note; do
  [ "$(q e2e "SELECT pg_get_userbyid(relowner) FROM pg_class WHERE relname = '$table'")" = a2p_admin ] || fail "$table was not restored, or belongs to another"
done
[ "$(rights e2e | grep -v '^trap\|^note')" = "$(rights a2p)" ] || fail "after what the roles added, a restored database has other rights"

run drop e2e || fail "drop"
run drop e2e || fail "drop, again, as after one that was interrupted"
if grep -qx e2e <<<"$(databases)" || [ -e "$tmp/config/a2p/database/e2e" ]; then fail "drop left the database or its files"; fi

# No password in an argument, the environment, an output or PostgreSQL's log.
grep -oE ':[0-9a-f]{32}@' "$tmp/urls" | tr -d ':@' | sort -u >"$tmp/passwords"
[ "$(wc -l <"$tmp/passwords")" -ge 5 ] || fail "the test did not see the passwords"
docker logs "$CONTAINER" >"$tmp/log" 2>&1
if grep -qFf "$tmp/passwords" "$tmp/seen" "$tmp/outputs" "$tmp/log"; then fail "a password was shown"; fi
echo "database_test: ok"
