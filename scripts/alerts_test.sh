#!/usr/bin/env bash
# The alerts of platform/alerts/: Prometheus understands them, each fires on what it is for and not
# otherwise, each has a test and a section in the how-to, and they ask for metrics that a2p has.
set -euo pipefail
cd "$(dirname "$0")/.."

fail() { echo "alerts_test: $*" >&2; exit 1; }

rules=platform/alerts/a2p.yaml
promtool check rules "$rules"
promtool test rules platform/alerts/a2p_test.yaml

page=docs/how-to/answer-an-alert.md
for alert in $(sed -n 's/.*- alert: //p' "$rules"); do
  grep -qx "## $alert" "$page" || fail "$page has no section $alert"
  grep -q "how-to/answer-an-alert/#${alert,,}\$" "$rules" || fail "$alert does not name its section of $page"
  grep -q "$alert" platform/alerts/a2p_test.yaml || fail "$alert has no test"
done
for metric in $(sed 's/#.*//' "$rules" | grep -oE '\ba2p_[a-z_]+' | sed -E 's/_(count|sum|bucket)$//' | sort -u); do
  grep -rqF "\"$metric\"" internal --include='*.go' || fail "a2p has no metric $metric"
  grep -qF "\`$metric\`" docs/reference/metrics.md || fail "docs/reference/metrics.md does not have $metric"
done
echo "alerts_test: every alert fires on what it is for, and has a page"
