#!/bin/sh
# start.sh USERS PASSWORD COMMAND...: the start of a redis, which templates/redis.yaml gives to `sh -c`.
# Makes the administrator's password, new at each start, keeps it in PASSWORD, a file in the pod's
# memory, for the jobs of the attachments, and writes into USERS, Redis's users' file on the volume,
# that `default` is off and what the digest of `a2p_admin` is. Then runs COMMAND.
set -eu
umask 077
users="$1" password="$2"
shift 2

secret="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
# The same form as Redis keeps a password in: `#` and its SHA-256.
digest="$(printf %s "$secret" | sha256sum | cut -d' ' -f1)"
# An empty password would have a digest too.
[ ${#secret} = 64 ] && [ ${#digest} = 64 ] || { echo "start: no password could be made" >&2; exit 1; }
printf %s "$secret" >"$password"

# ACL SAVE writes every user, these two among those of the attachments, in an order of its own.
# Without a line for it, Redis makes a `default` that needs no password.
{
  if [ -e "$users" ]; then
    grep -viE '^[[:space:]]*user[[:space:]]+(default|a2p_admin)([[:space:]]|$)' "$users" || [ $? = 1 ]
  fi
  echo "user default off -@all"
  echo "user a2p_admin on #$digest ~* &* +@all"
} >"$users.new"
mv -f "$users.new" "$users"

exec "$@"
