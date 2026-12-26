#!/bin/sh
# kafka.sh ACTION [USER [HOST]]: the commands of a kafka, which files/job.sh gives to `sh -c`: `port`,
# `more` and `url` in the job, the others inside the pod of the service, where the tools of Kafka are
# the administrator without a password, on a listener that only this pod can reach. A password comes on
# standard input and goes to a tool on its standard input, never in an argument, in the environment or
# in a file. Nothing that a tool answers to it is printed: an error can repeat it.
#   port              the port of the Service
#   more USER HOST    what the Secret has besides that of every kind, as members of a JSON object
#   url USER HOST     nothing: a kafka has no address with a password in it
#   login USER HOST   `ok` when HOST accepts the password and allows the user what it needs, `refused` when it
#                     refuses either; fails when it says neither
#   alter USER        makes the user, or gives it the password: every operation on every topic, group and
#                     transactional id, and none on the cluster
#   drop USER         takes the rules of the user, then its credential: one that does not exist is dropped
# Kafka closes no connection on demand. One that was opened with a former password, or by a user that is
# dropped, ends as platform/kafka/files/start.sh says; without its rules, a dropped user can do nothing meanwhile.
set -eu
action="$1" user="${2:-}" host="${3:-}"
port=9092
fail() { echo "kafka: $*" >&2; exit 1; }
# hex PASSWORD: it is one that files/job.sh made. Another one is not a part of a setting.
hex() { [ ${#1} = 64 ] && case "$1" in *[!0-9a-f]*) false ;; esac; }
# The user of an attachment, whose name is a part of a setting.
case "$user" in
  *[!a-z0-9_-]*) fail "$user is no user of an attachment" ;;
  "" | att_*) ;;
  *) fail "$user is no user of an attachment" ;;
esac
# Each tool is a Java of its own, of about 95 MiB, in the memory of the pod, beside the broker: a small one,
# and without the port that Kafka opens for JMX by default.
export PATH="$PATH:/opt/kafka/bin" KAFKA_HEAP_OPTS=-Xmx64m KAFKA_JMX_OPTS=" " \
  KAFKA_JVM_PERFORMANCE_OPTS="-XX:+UseSerialGC -XX:TieredStopAtLevel=1"
# A kafka that does not answer must not keep a process in its pod: a tool gives up after 20 seconds.
patience='default.api.timeout.ms=20000
request.timeout.ms=10000'
# alone: one job at a time has a tool in the pod. With four at once, the pod of a small plan under load was
# killed for its memory, with the broker. LOCK is for scripts/platform_test.sh. Ends with this script.
alone() {
  exec 9>"${LOCK:-/tmp/attachment.lock}"
  tries=0
  until flock -n 9; do
    [ "$tries" -lt 30 ] || fail "the jobs of other attachments kept the service busy"
    tries=$((tries + 1))
    sleep 1
  done
}
# administer TOOL OPTION...: NODE is for the tests: a node that does not answer.
administer() {
  tool="$1"
  shift
  "$tool" --bootstrap-server "${NODE:-127.0.0.1:9091}" --command-config /dev/fd/3 "$@" 2>/dev/null 3<<CONFIG
$patience
CONFIG
}
# rules --add|--remove...: the rules of the user of an attachment.
rules() {
  administer kafka-acls.sh "$@" --allow-principal "User:$user" --operation All --topic '*' --group '*' --transactional-id '*' >/dev/null
}

case "$action" in
  port) echo "$port" ;;
  more) printf ',"bootstrap":"%s:%s","mechanism":"SCRAM-SHA-512","protocol":"SASL_PLAINTEXT"\n' "$host" "$port" ;;
  url) ;;
  login)
    password="$(cat)"
    hex "$password" || { echo refused; exit 0; }
    alone
    # A question about a group that nobody made: a user without rules is told that it may not ask.
    said="$(printf '%s\n' "$patience" security.protocol=SASL_PLAINTEXT sasl.mechanism=SCRAM-SHA-512 \
      "sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username=\"$user\" password=\"$password\";" |
      kafka-consumer-groups.sh --bootstrap-server "$host:$port" --command-config /dev/stdin --describe --group a2p-login 2>&1)" || said=""
    case "$said" in
      *SaslAuthenticationException* | *GroupAuthorizationException*) echo refused ;;
      *GroupIdNotFoundException*) echo ok ;;
      *) fail "the service does not answer at $host" ;;
    esac
    ;;
  alter)
    password="$(cat)"
    hex "$password" || fail "no password was given"
    alone
    printf 'SCRAM-SHA-512=password=%s\n' "$password" |
      administer kafka-configs.sh --alter --entity-type users --entity-name "$user" --add-config-file /dev/stdin >/dev/null ||
      fail "the alteration of the user $user failed"
    rules --add || fail "the user $user did not get its rules"
    ;;
  drop)
    alone
    rules --remove --force || fail "the rules of the user $user could not be removed"
    # The removal fails for a user that does not exist, which then has no credential to show.
    administer kafka-configs.sh --alter --entity-type users --entity-name "$user" --delete-config SCRAM-SHA-512 >/dev/null || {
      left="$(administer kafka-configs.sh --describe --entity-type users --entity-name "$user")" && [ -z "$left" ]
    } || fail "the removal of the user $user failed"
    ;;
  *) fail "no action $action" ;;
esac
