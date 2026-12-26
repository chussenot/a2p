#!/bin/sh
# rabbitmq.sh ACTION [USER [HOST]]: the commands of a rabbitmq, which files/job.sh gives to `sh -c`:
# `port`, `more` and `url` in the job, the others inside the pod of the service, where rabbitmqctl is
# the administrator without a password, and where Erlang and its AMQP client are. A password comes on
# standard input and goes to rabbitmqctl and to Erlang on their standard input, never in an argument
# or in the environment. Nothing that they answer to a command with a password is printed.
#   port              the port of the Service
#   more              what the Secret has besides that of every kind, as members of a JSON object
#   url USER HOST     the address that the Secret has, with the password
#   login USER HOST   `ok` when HOST accepts the password over AMQP, `refused` when it refuses it or the
#                     virtual host; fails when it says neither
#   alter USER        makes the user, or gives it the password: without tags, with every right in the virtual host
#   drop USER         deletes the user, then closes its connections, so that none is opened in between:
#                     one that does not exist is dropped
set -eu
action="$1" user="${2:-}" host="${3:-}"
port=5672 vhost=/
fail() { echo "rabbitmq: $*" >&2; exit 1; }
# hex PASSWORD: it is one that files/job.sh made. Another one is not a part of an address.
hex() { [ ${#1} = 64 ] && case "$1" in *[!0-9a-f]*) false ;; esac; }
# The user of an attachment, whose name is a part of an address and a line of a list.
case "$user" in
  *[!a-z0-9_-]*) fail "$user is no user of an attachment" ;;
  "" | att_*) ;;
  *) fail "$user is no user of an attachment" ;;
esac
# administer COMMAND...: rabbitmqctl, which reaches the node of this pod with the cookie of its volume.
# A rabbitmq that does not answer must not keep a process in its pod: rabbitmqctl gives up after 30
# seconds by itself. No `timeout`: it leaves a process to the pod. What it says of a failure is not
# printed: it has a digest of the cookie. NODE is for the tests: a node that
# does not answer.
administer() { rabbitmqctl --quiet --timeout 30 ${NODE:+--node "$NODE"} "$@" 2>/dev/null; }
# has LIST: the user has a line in that list of rabbitmqctl, whose first column is the user.
has() { printf '%s\n' "$1" | cut -f1 | grep -qxF -e "$user"; }
# alone: one job at a time is at work in the pod. With four at once, the pod of a small plan was killed for its
# memory, with the broker. 75 tells files/job.sh to try again. LOCK is for scripts/platform_test.sh.
alone() {
  exec 9>"${LOCK:-/etc/rabbitmq/attachment.lock}"
  flock -n 9 || exit 75
}
# disconnect: closes the connections of the user, which outlive its password.
disconnect() {
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    # Each time: a client that does not answer keeps a connection that was asked to end once.
    administer close_all_user_connections "$user" "the credential was replaced or ended" >/dev/null ||
      fail "the connections of the user $user could not be closed"
    open="$(administer list_connections user --no-table-headers)" || fail "the service does not say which connections it has"
    has "$open" || return 0
    sleep 1
  done
  fail "a connection of the user $user did not close"
}

case "$action" in
  port) echo "$port" ;;
  more) printf ',"vhost":"%s"\n' "$vhost" ;;
  url) printf 'amqp://%s:%s@%s:%s/%%2F\n' "$user" "$(cat)" "$host" "$port" ;;
  login)
    password="$(cat)"
    hex "$password" || { echo refused; exit 0; }
    alone
    # The AMQP client of the image, without a node of its own: it opens no port. Erlang reads the
    # password on its standard input, and what the client logs of a refusal is not printed.
    # shellcheck disable=SC2016 # Erlang, not a variable of this script
    said="$(printf '%s\n' "$password" | erl -noshell -pa "$RABBITMQ_HOME"/plugins/*/ebin -eval '
      [User, Host, Port] = init:get_plain_arguments(),
      Password = string:trim(io:get_line("")),
      logger:set_primary_config(level, none),
      {ok, Address} = amqp_uri:parse("amqp://" ++ User ++ ":" ++ Password ++ "@" ++ Host ++ ":" ++ Port ++ "/%2F?connection_timeout=10000"),
      Said = case amqp_connection:start(Address) of
        {ok, Connection} -> catch amqp_connection:close(Connection, 5000), "ok";
        {error, {auth_failure, _}} -> "refused";
        {error, auth_failure} -> "refused";
        {error, not_allowed} -> "refused";
        _ -> "no answer"
      end,
      io:put_chars(Said ++ "\n"),
      halt(0).' -extra "$user" "$host" "$port" 2>/dev/null)" || said=""
    case "$said" in
      ok | refused) echo "$said" ;;
      *) fail "the service does not answer at $host" ;;
    esac
    ;;
  alter)
    password="$(cat)"
    hex "$password" || fail "no password was given"
    alone
    # 67 is rabbitmqctl's answer for a user that does not exist, which is then made.
    former=yes
    printf %s "$password" | administer change_password "$user" >/dev/null || {
      [ $? = 67 ] && former="" && printf %s "$password" | administer add_user "$user" >/dev/null
    } || fail "the alteration of the user $user failed"
    # At each delivery, so that the user is what the chart says and nothing more.
    administer set_user_tags "$user" >/dev/null && administer set_permissions --vhost "$vhost" "$user" '.*' '.*' '.*' >/dev/null ||
      fail "the user $user did not get its rights"
    if [ -n "$former" ]; then
      # A client that gave the former password can wait for the 10 seconds of handshake_timeout before it
      # opens its connection, which no list has until then. Others may work meanwhile.
      exec 9>&-
      sleep 11
      alone
    fi
    disconnect
    ;;
  drop)
    alone
    # Deleting a user that does not exist succeeds; closing the connections of one too.
    administer delete_user "$user" >/dev/null || fail "the removal of the user $user failed"
    users="$(administer list_users --no-table-headers)" || fail "the service does not say whether the user $user exists"
    if has "$users"; then fail "the user $user is not deleted"; fi
    disconnect
    ;;
  *) fail "no action $action" ;;
esac
