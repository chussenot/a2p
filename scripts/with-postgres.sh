#!/usr/bin/env bash
# with-postgres.sh COMMAND [ARGUMENT...]: runs the command with a PostgreSQL of its own in
# Docker, in memory, and removes it at the end, also when the command fails or is interrupted.
# A2P_TEST_DATABASE_URL is the superuser's address; a2p_server has the same password, and no
# limit of connections: the tests are many servers at once.
set -euo pipefail
image=postgres:18.7-alpine
roles="$(dirname "$0")/../internal/store/roles.sql"

name="a2p-test-postgres-$$"
command=""
cleanup() {
  # The whole process group: go test leaves its test binaries behind when it alone is stopped.
  [ -z "$command" ] || kill -- "-$command" 2>/dev/null || true
  docker rm --force --volumes "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

POSTGRES_PASSWORD="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
export POSTGRES_PASSWORD
# Nothing is kept, so nothing waits for the disk; the write-ahead log counts as memory here.
docker run --detach --name "$name" --memory 1g --publish 127.0.0.1::5432 \
  --env POSTGRES_PASSWORD --tmpfs /var/lib/postgresql "$image" \
  -c fsync=off -c max_wal_size=128MB >/dev/null
# Over TCP: while the image prepares the database, PostgreSQL listens on its socket only.
for ((i = 0; ; i++)); do
  ! docker exec "$name" pg_isready --quiet --host 127.0.0.1 || break
  if [ "$i" -ge 120 ]; then
    echo "with-postgres: PostgreSQL did not start" >&2
    docker logs "$name" >&2
    exit 1
  fi
  sleep 0.5
done
{ cat "$roles"; echo "ALTER ROLE a2p_server CONNECTION LIMIT -1 PASSWORD '$POSTGRES_PASSWORD';"; } |
  docker exec --interactive "$name" psql --quiet --no-psqlrc --set ON_ERROR_STOP=1 --username postgres
address="$(docker port "$name" 5432/tcp)"
export A2P_TEST_DATABASE_URL="postgres://postgres:$POSTGRES_PASSWORD@$address/postgres?sslmode=disable"
unset POSTGRES_PASSWORD

# In the background, or bash would only act on a signal once the command ends; with -m, in a
# process group of its own.
set -m
"$@" &
command=$!
code=0
wait "$command" || code=$?
command=""
exit "$code"
