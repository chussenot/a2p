#!/bin/sh
# start.sh DATA COMMAND...: the start of a postgresql, which templates/postgresql.yaml gives to `sh -c`.
# The first time, makes in DATA, on the volume, a cluster whose superuser `postgres` has a password
# that nothing keeps, the database `app`, and the role `app_owner`, which cannot log in and has every
# right there but that of its owner. Each time, writes who may connect. Then runs COMMAND.
set -eu
umask 077
data="$1"
shift

if [ ! -e "$data/PG_VERSION" ]; then
  # What a first start left when it stopped half-way served nobody: again, from nothing.
  rm -rf "$data.new"
  secret="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
  [ ${#secret} = 64 ] || { echo "start: no password could be made" >&2; exit 1; }
  # The locale is PostgreSQL's own: another image, with another C library, sorts the same.
  printf '%s\n' "$secret" | initdb --pgdata="$data.new" --username=postgres --pwfile=/dev/stdin \
    --auth-local=peer --auth-host=scram-sha-256 --encoding=UTF8 --locale-provider=builtin --locale=C.UTF-8 >/dev/null
  # On its socket only, which this pod alone can reach.
  pg_ctl --pgdata="$data.new" --options="-c listen_addresses=''" --wait --silent start >/dev/null
  # PUBLIC is every role: a user of an attachment reaches `app` as a member of `app_owner`, and nothing else.
  # The database stays the superuser's: its owner can give it settings (ALTER DATABASE), which the sessions of the
  # superuser would have too, as a search_path that makes them call a function of an agent.
  psql --quiet --no-psqlrc --set=ON_ERROR_STOP=1 --username=postgres --dbname=postgres <<'SQL'
CREATE ROLE app_owner NOLOGIN;
CREATE DATABASE app;
REVOKE ALL ON DATABASE app, postgres, template1 FROM PUBLIC;
GRANT CONNECT, CREATE, TEMPORARY ON DATABASE app TO app_owner;
\connect app
ALTER SCHEMA public OWNER TO app_owner;
SQL
  pg_ctl --pgdata="$data.new" --mode=fast --wait --silent stop >/dev/null
  mv "$data.new" "$data"
fi

# Written at each start, so that a change of the chart reaches a postgresql that exists. The superuser
# comes through the socket, as the user `postgres` of this pod, and from nowhere else; everyone else
# comes from the network, with a password.
cat >"$data/pg_hba.conf" <<'HBA'
local all postgres peer
host all postgres all reject
host all all all scram-sha-256
HBA

exec "$@"
