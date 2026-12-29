#!/usr/bin/env bash
# Three pins are written in several files, which nothing else keeps in step: the mise
# version (mise.toml, the session hook, every workflow), the Ponytail tag (the
# session hook, .claude/settings.json) and the PostgreSQL image (the tests, the cluster).
# Fails when the copies disagree.
set -euo pipefail
cd "$(dirname "$0")/.."

# same WHAT PATTERN FILE...: the first match of PATTERN is the same in every FILE.
same() {
  local what="$1" pattern="$2" want="" got file
  shift 2
  for file in "$@"; do
    got="$(grep -oE -m1 "$pattern" "$file" | grep -oE '[0-9]+(\.[0-9]+)+' || true)"
    [ -n "$got" ] || { echo "pins_test: no $what in $file" >&2; exit 1; }
    want="${want:-$got}"
    [ "$got" = "$want" ] || { echo "pins_test: $what is $got in $file and $want in $1" >&2; exit 1; }
  done
}
# Every workflow that installs mise; automerge.yml does not, and runs no pinned tool but jq.
mapfile -t with_mise < <(grep -l 'jdx/mise-action' .github/workflows/*.yml)
same "mise version" '(min_version|MISE_VERSION)[:= ]+"[0-9.]+"' \
  mise.toml .claude/hooks/session-start.sh "${with_mise[@]}"
same "Ponytail tag" '(ponytail#|"ref": ")v[0-9.]+' .claude/hooks/session-start.sh .claude/settings.json
same "PostgreSQL image" 'postgres:[0-9.]+-alpine( |$)' scripts/with-postgres.sh platform/a2p-database/postgresql.yaml \
  platform/a2p-database/backup.yaml scripts/database.sh
echo "pins_test: ok"
