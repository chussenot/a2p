#!/bin/sh
# postgresql.sh ACTION [USER [HOST]]: the commands of a postgresql, which files/job.sh gives to `sh -c`:
# `port`, `more` and `url` in the job, the others inside the pod of the service, where psql is and where
# the superuser comes through the socket without a password. A password comes on standard input and
# goes to psql on its standard input, never in an argument or in the environment. Nothing that psql
# answers to a statement with a password is printed: an error can repeat the statement.
#   port              the port of the Service
#   more              what the Secret has besides that of every kind, as members of a JSON object
#   url USER HOST     the address that the Secret has, with the password
#   login USER HOST   `ok` when HOST accepts the password, `refused` when it refuses it; fails when it says neither
#   alter USER        makes the user, or gives it the password: a member of `app_owner`, whose sessions act as it
#   drop USER         closes the connections of the user, gives what it owns to `app_owner`, and drops it:
#                     one that does not exist is dropped
set -eu
action="$1" user="${2:-}" host="${3:-}"
port=5432 database=app
fail() { echo "postgresql: $*" >&2; exit 1; }
# hex PASSWORD: it is one that files/job.sh made. Another one is not a word of a statement.
hex() { [ ${#1} = 64 ] && case "$1" in *[!0-9a-f]*) false ;; esac; }
# The user of an attachment, and no role of the service's own: its name is written between quotes, as
# it can have hyphens, and has no quote itself.
case "$user" in
  *[!a-z0-9_-]*) fail "$user is no user of an attachment" ;;
  "" | att_*) ;;
  *) fail "$user is no user of an attachment" ;;
esac
# administer: the statements of its standard input, as the superuser, in the database of the users.
# A postgresql that does not answer must not keep a process in its pod: 10 seconds for a connection,
# 30 for a statement. No `timeout`: it leaves a process to PostgreSQL, whose log then has a line for it.
# Names are looked up among PostgreSQL's own alone: agents make functions in `public`, and one with the
# very types of a call would be preferred, and run as the superuser.
administer() {
  PGCONNECT_TIMEOUT=10 PGOPTIONS='-c statement_timeout=30s -c search_path=pg_catalog' psql --quiet --no-psqlrc --no-align --tuples-only \
    --set=ON_ERROR_STOP=1 --username=postgres --dbname="$database"
}
# secretly STATEMENT: one that has a password. Neither it nor its failure is in the log of
# PostgreSQL, and psql says nothing here.
secretly() {
  printf "SET log_statement = 'none'; SET log_min_error_statement = 'panic'; SET log_min_duration_statement = -1;\n%s;\n" "$1" |
    administer >/dev/null 2>&1
}
# disconnect: closes the connections of the user, which PostgreSQL leaves open when its password changes.
# With them, the logins that have not ended, of whoever they are: one that began before the password was
# replaced is accepted after it with the former one.
disconnect() {
  open="$(printf "SELECT pg_terminate_backend(pid, 10000) FROM pg_stat_activity WHERE usename = '%s' OR usename IS NULL AND backend_type = 'client backend' \\\\g /dev/null\nSELECT count(*) FROM pg_stat_activity WHERE usename = '%s';\n" \
    "$user" "$user" | administer)" || fail "the connections of the user $user could not be closed"
  [ "$open" = 0 ] || fail "a connection of the user $user did not close"
}

case "$action" in
  port) echo "$port" ;;
  more) printf ',"database":"%s"\n' "$database" ;;
  url) printf 'postgresql://%s:%s@%s:%s/%s\n' "$user" "$(cat)" "$host" "$port" "$database" ;;
  login)
    password="$(cat)"
    hex "$password" || { echo refused; exit 0; }
    # Without a terminal, psql reads the password that the service asks for on its standard input.
    if said="$(printf '%s\n' "$password" | PGCONNECT_TIMEOUT=10 psql --quiet --no-psqlrc --no-align --tuples-only \
      --host="$host" --port="$port" --username="$user" --dbname="$database" --command='SELECT 1' 2>&1)"; then
      echo ok
      exit 0
    fi
    case "$said" in
      # As PostgreSQL says it of a wrong password, of a user that does not exist, and of one that a release stopped half-way.
      *"password authentication failed for user"* | *"is not permitted to log in"*) echo refused ;;
      *) fail "the service does not answer at $host, or has no connection left" ;;
    esac
    ;;
  alter)
    password="$(cat)"
    hex "$password" || fail "no password was given"
    # The creation fails for a user that exists, which then gets the password.
    secretly "CREATE ROLE \"$user\" LOGIN PASSWORD '$password' IN ROLE app_owner" ||
      secretly "ALTER ROLE \"$user\" LOGIN PASSWORD '$password'" || fail "the alteration of the user $user failed"
    # What it makes belongs to app_owner, and stays when the user goes.
    printf 'SET client_min_messages = warning;\nALTER ROLE "%s" SET role = app_owner;\nGRANT app_owner TO "%s";\n' "$user" "$user" | administer >/dev/null ||
      fail "the user $user did not become a member of app_owner"
    disconnect
    ;;
  drop)
    found="$(printf "SELECT count(*) FROM pg_roles WHERE rolname = '%s';\n" "$user" | administer)" || fail "the service does not answer"
    case "$found" in
      0) exit 0 ;;
      1) ;;
      *) fail "the service does not say whether the user $user exists" ;;
    esac
    # No new connection, then none: the role is dropped only when the last one is closed.
    printf 'ALTER ROLE "%s" NOLOGIN;\n' "$user" | administer >/dev/null || fail "the user $user can still log in"
    disconnect
    # DROP OWNED revokes what was granted to the role: without it, DROP ROLE fails on a grant.
    printf 'REASSIGN OWNED BY "%s" TO app_owner;\nDROP OWNED BY "%s";\nDROP ROLE "%s";\n' "$user" "$user" "$user" | administer >/dev/null ||
      fail "the removal of the user $user failed"
    ;;
  *) fail "no action $action" ;;
esac
