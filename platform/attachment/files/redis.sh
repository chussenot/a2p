#!/bin/sh
# redis.sh ACTION [USER [HOST]]: the commands of a redis, which files/job.sh gives to `sh -c`: `port` and
# `url` in the job, the others inside the pod of the service, where redis-cli and the administrator's
# password are. A password comes on standard input and goes to redis-cli on its standard input, never
# in an argument. Nothing that redis-cli answers is printed: an error can repeat the command.
#   port              the port of the Service
#   more              what the Secret has besides that of every kind, as members of a JSON object: nothing
#   url USER HOST     the address that the Secret has, with the password
#   login USER HOST   `ok` when HOST accepts the password, `refused` when it refuses it; fails when it says neither
#   alter USER        makes the user, or gives it the password, and keeps that in the users' file
#   drop USER         drops the user and closes its connections, and keeps that: one that does not exist is dropped
set -eu
action="$1" user="${2:-}" host="${3:-}"
port=6379
line='
'
fail() { echo "redis: $*" >&2; exit 1; }
# ask HOST: the replies to the commands of its standard input, one a line. A redis that does not
# answer must not keep a process in its pod: 20 seconds. redis-cli ends with 0 whatever happened.
ask() { timeout 20 redis-cli -h "$1" -p "$port" 2>/dev/null; }
# hex PASSWORD: it is one that files/job.sh made. Another one is not a word of a command.
hex() { [ ${#1} = 64 ] && case "$1" in *[!0-9a-f]*) false ;; esac; }
# administer STEP...: the commands of its standard input, after the administrator's login, for
# 127.0.0.1, which only this pod can reach. Names the first step that was not served.
administer() {
  # Where platform/redis/ keeps it, new at each start of the pod. ADMIN is for scripts/platform_test.sh.
  admin="$(cat "${ADMIN:-/run/a2p/admin-password}")"
  replies="$({ printf 'AUTH a2p_admin %s\n' "$admin"; cat; } | ask 127.0.0.1)" || fail "the service does not answer"
  [ -n "$replies" ] || fail "the service does not answer"
  for step in "the administrator's login" "$@"; do
    case "${replies%%"$line"*}" in
      OK) ;;
      "" | *[!0-9]*) fail "$step failed" ;; # else a number, of what was dropped or closed
    esac
    case "$replies" in *"$line"*) replies="${replies#*"$line"}" ;; *) replies="" ;; esac
  done
}

case "$action" in
  port) echo "$port" ;;
  more) ;;
  url) printf 'redis://%s:%s@%s:%s\n' "$user" "$(cat)" "$host" "$port" ;;
  login)
    password="$(cat)"
    hex "$password" || { echo refused; exit 0; }
    reply="$(printf 'AUTH %s %s\n' "$user" "$password" | ask "$host")" || fail "the service does not answer at $host"
    case "$reply" in
      OK) echo ok ;;
      WRONGPASS*) echo refused ;;
      *) fail "the service does not answer at $host, or has no connection left" ;;
    esac
    ;;
  alter)
    password="$(cat)"
    hex "$password" || fail "no password was given"
    # Every command but those that administer, as ACL, CONFIG, SHUTDOWN, DEBUG and MONITOR.
    # The connections last: Redis keeps those of a user that gets another password, and one whose
    # alteration was refused still needs its own.
    printf 'ACL SETUSER %s reset on ~* &* +@all -@admin >%s\nACL SAVE\nCLIENT KILL USER %s\n' "$user" "$password" "$user" |
      administer "the alteration of the user $user" "ACL SAVE" "the end of the connections of the user $user"
    ;;
  drop)
    # Without ACL SAVE the next start of the pod would have the user again.
    printf 'ACL DELUSER %s\nACL SAVE\n' "$user" | administer "the removal of the user $user" "ACL SAVE"
    ;;
  *) fail "no action $action" ;;
esac
