#!/usr/bin/env bash
# Self-test of scripts/automerge.sh against a stand-in for gh: which pull requests it
# merges, and that it merges nothing else.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# The stand-in answers from files and records every call that changes something.
cat >"$tmp/gh" <<'GH'
#!/usr/bin/env bash
case "$*" in
  *"-X PUT"* | *"-X DELETE"* | *"-X POST"*) echo "$*" >>"$FIX/writes" ;;
  *"/commits/"*"/pulls"*) cat "$FIX/pulls.json" ;;
  *"/files"*) # with the script's own --jq expression, so that the test covers it
    while [ $# -gt 1 ] && [ "$1" != --jq ]; do shift; done
    jq -r "$2" "$FIX/files.json" ;;
  *"/actions/runs"*) cat "$FIX/runs.json" ;;
  *) echo "gh stand-in: unexpected call: $*" >&2; exit 1 ;;
esac
GH
chmod +x "$tmp/gh"
export FIX="$tmp" GITHUB_REPOSITORY=owner/repo PATH="$tmp:$PATH"

good_pr='[{"number":7,"state":"open","draft":false,"user":{"login":"owner"},
  "head":{"sha":"abc","ref":"work","repo":{"full_name":"owner/repo"}},
  "base":{"ref":"main","repo":{"default_branch":"main"}}}]'
good_runs='{"workflow_runs":[{"name":"ci","event":"pull_request","status":"completed","conclusion":"success"},
  {"name":"docs","event":"pull_request","status":"completed","conclusion":"success"}]}'

plain='[{"filename":"docs/a.md"}]'
# check NAME EXPECTED PR_FILTER RUNS_FILTER FILES_JSON: EXPECTED is a part of the output; the
# pull request is merged only when it is "merged #7".
check() {
  jq "$3" <<<"$good_pr" >"$tmp/pulls.json"
  jq "$4" <<<"$good_runs" >"$tmp/runs.json"
  printf '%s\n' "$5" >"$tmp/files.json"
  : >"$tmp/writes"
  local out
  out="$(scripts/automerge.sh abc)" || { echo "automerge_test: $1: exit $?" >&2; exit 1; }
  grep -qF "$2" <<<"$out" || { echo "automerge_test: $1: expected '$2', got '$out'" >&2; exit 1; }
  if [ "$2" = "merged #7" ]; then
    grep -q -- '-X PUT repos/owner/repo/pulls/7/merge -f merge_method=merge -f sha=abc' "$tmp/writes" ||
      { echo "automerge_test: $1: no merge call" >&2; exit 1; }
    [ "$(wc -l <"$tmp/writes")" = 4 ] || { echo "automerge_test: $1: expected merge, branch deletion, 2 dispatches" >&2; exit 1; }
  else
    [ ! -s "$tmp/writes" ] || { echo "automerge_test: $1: it changed something: $(cat "$tmp/writes")" >&2; exit 1; }
  fi
}

check "ready and green" "merged #7" . . "$plain"
check "a draft" "is a draft" '.[0].draft = true' . "$plain"
check "from a fork" "another repository" '.[0].head.repo.full_name = "x/repo"' . "$plain"
check "not the owner's" "not opened by the owner" '.[0].user.login = "dependabot[bot]"' . "$plain"
check "another base" "not for the default branch" '.[0].base.ref = "next"' . "$plain"
check "a newer head" "no open pull request" '.[0].head.sha = "def"' . "$plain"
check "closed" "no open pull request" '.[0].state = "closed"' . "$plain"
check "a workflow changed" "only the owner merges" . . '[{"filename":".github/workflows/ci.yml"}]'
check "the rule changed" "only the owner merges" . . '[{"filename":"scripts/automerge.sh"}]'
check "a workflow moved away" "only the owner merges" . . '[{"filename":"old/ci.yml","previous_filename":".github/workflows/ci.yml"}]'
check "the permissions changed" "only the owner merges" . . '[{"filename":".claude/settings.json"}]'
check "a self-improvement" "self-improvement change" '.[0].head.ref = "improve/x"' . "$plain"
check "too many files" "too many files" . . "$(jq -n '[range(3000) | {filename: "f\(.)"}]')"
check "ci failed" "not green: ci" . '.workflow_runs[0].conclusion = "failure"' "$plain"
check "docs still running" "not green: docs" . '.workflow_runs[1].status = "in_progress" | .workflow_runs[1].conclusion = null' "$plain"
check "ci has not run" "ci has not run" . '.workflow_runs |= map(select(.name != "ci"))' "$plain"
AUTOMERGE_DRY_RUN=1 check "dry run" "would merge #7" . . "$plain"
echo "automerge_test: ok"
