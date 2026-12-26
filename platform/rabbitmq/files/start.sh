#!/bin/sh
# start.sh CONFIGURATION MEMORY COMMAND...: the start of a rabbitmq, which templates/rabbitmq.yaml gives
# to `sh -c`. The first time, makes the Erlang cookie, which rabbitmqctl in this pod needs and nothing
# else has, in the home directory, on the volume. Each time, writes into CONFIGURATION, a directory in
# the pod's memory, that the broker has the virtual host `/` and no user, no plugin, and MEMORY
# mebibytes. Then runs COMMAND.
set -eu
umask 077
configuration="$1" memory="$2"
shift 2

cookie="$HOME/.erlang.cookie"
if [ ! -s "$cookie" ]; then
  secret="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
  [ ${#secret} = 64 ] || { echo "start: no cookie could be made" >&2; exit 1; }
  printf %s "$secret" >"$cookie.new"
  # Erlang refuses a cookie that its owner can write.
  chmod 400 "$cookie.new"
  mv -f "$cookie.new" "$cookie"
fi

# Written at each start, so that a change of the chart reaches a rabbitmq that exists.
# A broker that has definitions to load makes no user `guest`: its only users are those of the
# attachments, and `guest`, if one is ever made, comes from this pod only. Nobody logs in without a
# name: the mechanism ANONYMOUS, which stands for `guest`, is not offered.
cat >"$configuration/rabbitmq.conf" <<CONF
listeners.tcp.default = 5672
handshake_timeout = 10000
loopback_users.guest = true
anonymous_login_user = none
definitions.import_backend = local_filesystem
definitions.local.path = $configuration/definitions.json
vm_memory_high_watermark.relative = 0.4
total_memory_available_override_value = ${memory}MiB
log.console = true
log.file = false
CONF
echo '{"vhosts":[{"name":"/"}]}' >"$configuration/definitions.json"
# Neither the management interface nor the metrics, which the image enables and which ask no password.
echo '[].' >"$configuration/enabled_plugins"

exec "$@"
