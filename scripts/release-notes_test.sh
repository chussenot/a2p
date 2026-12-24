#!/usr/bin/env bash
# Self-test of scripts/release-notes.sh: `mise run lint-scripts`.
set -euo pipefail
cd "$(dirname "$0")"
t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
fail() { echo "release-notes_test: $*" >&2; exit 1; }

printf '## [v1.0.0](url) - d\n- one\n- - -\n## v0.1.0 - d\n- old\n' > "$t/c"
[ "$(./release-notes.sh v1.0.0 "$t/c")" = "- one" ] || fail "section"
if ./release-notes.sh v2.0.0 "$t/c" 2>/dev/null; then fail "a missing section passed"; fi

{ echo '## v1.0.0 - d'; for i in $(seq 2000); do printf -- '- %0100d\n' "$i"; done; } > "$t/c"
out="$(./release-notes.sh v1.0.0 "$t/c")"
[ "${#out}" -lt 125000 ] || fail "long notes not cut: ${#out}"
case "$out" in *"has the full list._") ;; *) fail "the cut is not announced" ;; esac
