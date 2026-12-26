#!/bin/sh
# mysql.sh ACTION [USER [HOST]]: the commands of a mysql, which files/job.sh gives to `sh -c`: `port`,
# `more` and `url` in the job, the others inside the pod of the service, where the mysql client is and
# where the administrator comes through the socket without a password. A password comes on standard
# input and goes to the client on its standard input, never in an argument or in the environment.
# Nothing that the client answers to a statement with a password is printed: an error can repeat the statement.
#   port              the port of the Service
#   more              what the Secret has besides that of every kind, as members of a JSON object
#   url USER HOST     the address that the Secret has, with the password
#   login USER HOST   `ok` when HOST accepts the password, `refused` when it refuses it; fails when it says neither
#   alter USER        makes the user, or gives it the password: for every host, with every right on `app` and none elsewhere
#   drop USER         drops the user, then closes its connections: one that does not exist is dropped
set -eu
action="$1" user="${2:-}" host="${3:-}"
port=3306 database=app
fail() { echo "mysql: $*" >&2; exit 1; }
# hex PASSWORD: it is one that files/job.sh made. Another one is not a word of a statement.
hex() { [ ${#1} = 64 ] && case "$1" in *[!0-9a-f]*) false ;; esac; }
# The user of an attachment, and no account of the service's own: its name is written between quotes,
# as it can have hyphens, and has no quote itself.
case "$user" in
  *[!a-z0-9_-]*) fail "$user is no user of an attachment" ;;
  "") ;;
  # MySQL would refuse it, in an answer that is not printed.
  att_*) [ ${#user} -le 32 ] || fail "the user $user has more than the 32 characters of an account of MySQL" ;;
  *) fail "$user is no user of an attachment" ;;
esac
# administer [OPTION]: the statements of its standard input, as `root@localhost`, until one fails.
# A mysql that does not answer must not keep a process in its pod: 10 seconds for a connection.
administer() { mysql --user=root --batch --skip-column-names --connect-timeout=10 "$@"; }
# secretly STATEMENT: one that has a password. It is not in a log of MySQL even when someone turned
# the general log on, and the client says nothing here.
secretly() { printf 'SET SESSION sql_log_off = 1;\n%s;\n' "$1" | administer >/dev/null 2>&1; }
# disconnect: closes the connections of the user, which outlive its password and its account. An event
# that runs is there too, with the host `%`: it is no connection, and one can always be running.
# The first time with the logins that have not ended, of whoever they are: one that began before the password was
# replaced is accepted after it with the former one. Not each time: others begin, and none may keep this from ending.
disconnect() {
  tries=0 pending=" OR user = 'unauthenticated user'"
  while :; do
    open="$(printf "SELECT id FROM information_schema.processlist WHERE user = '%s' AND host <> '%%'%s;\n" "$user" "$pending" | administer)" ||
      fail "the service does not say which connections the user $user has"
    [ -n "$open" ] || break
    [ "$tries" -lt 10 ] || fail "a connection of the user $user did not close"
    tries=$((tries + 1)) pending=""
    # One that ended meanwhile cannot be closed, which is no failure: the next look decides.
    for id in $open; do printf 'KILL %s;\n' "$id"; done | administer --force >/dev/null 2>&1 || true
    sleep 1
  done
}

case "$action" in
  port) echo "$port" ;;
  more) printf ',"database":"%s"\n' "$database" ;;
  url) printf 'mysql://%s:%s@%s:%s/%s\n' "$user" "$(cat)" "$host" "$port" "$database" ;;
  login)
    password="$(cat)"
    hex "$password" || { echo refused; exit 0; }
    # Without a terminal, the client reads the password that it asks for on its standard input. Without the
    # database, which the user can drop.
    if said="$(printf '%s\n' "$password" | mysql --user="$user" --password --host="$host" --port="$port" --protocol=tcp \
      --connect-timeout=10 --batch --skip-column-names --execute='SELECT 1' 2>&1)"; then
      echo ok
      exit 0
    fi
    case "$said" in
      # As MySQL says it of a wrong password and of a user that does not exist, of one that a release
      # stopped half-way, and when it has no user at all for another host than its own.
      *"ERROR 1045 "* | *"ERROR 3118 "* | *"ERROR 1130 "*) echo refused ;;
      *) fail "the service does not answer at $host, or has no connection left" ;;
    esac
    ;;
  alter)
    password="$(cat)"
    hex "$password" || fail "no password was given"
    # The creation fails for a user that exists, which then gets the password, and may log in again.
    secretly "CREATE USER '$user'@'%' IDENTIFIED BY '$password'" ||
      secretly "ALTER USER '$user'@'%' IDENTIFIED BY '$password' ACCOUNT UNLOCK" || fail "the alteration of the user $user failed"
    printf "GRANT ALL PRIVILEGES ON \`%s\`.* TO '%s'@'%%';\n" "$database" "$user" | administer >/dev/null ||
      fail "the user $user got no right on the database $database"
    disconnect
    ;;
  drop)
    # First, which also ends its events: those of an account that is only locked go on. A session that
    # is open outlives its account, with its rights.
    printf "DROP USER IF EXISTS '%s'@'%%';\n" "$user" | administer >/dev/null || fail "the removal of the user $user failed"
    disconnect
    ;;
  *) fail "no action $action" ;;
esac
