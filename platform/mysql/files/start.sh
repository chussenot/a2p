#!/bin/sh
# start.sh DATA COMMAND...: the start of a mysql, which templates/mysql.yaml gives to `sh -c`.
# The first time, makes in DATA, on the volume, the data of a server with the database `app` and
# one account that can log in: `root@localhost`, which has no password and comes through the socket
# of this pod only, as the server of this image resolves no name. Then runs COMMAND.
set -eu
umask 077
data="$1"
shift

if [ ! -e "$data/mysql.ibd" ]; then
  # What a first start left when it stopped half-way served nobody: again, from nothing.
  rm -rf "$data.new"
  # Nothing listens meanwhile. The file system of the container cannot be written: the temporary
  # files go beside the data. What it says is of no use in the log unless it fails.
  said="$(echo 'CREATE DATABASE app;' |
    mysqld --initialize-insecure --datadir="$data.new" --tmpdir="${data%/*}" --init-file=/dev/stdin 2>&1)" ||
    { printf '%s\n' "$said" >&2; exit 1; }
  mv "$data.new" "$data"
fi

exec "$@"
