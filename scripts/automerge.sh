#!/usr/bin/env bash
# Merge the pull request whose head is SHA, when it may be merged without the owner.
# .github/workflows/automerge.yml runs this, from the default branch, each time a check
# workflow ends, and when a pull request is marked ready (ready.yml ends).
#
#   scripts/automerge.sh SHA                       merge, or say why not and exit 0; an
#                                                  error only if GitHub refuses the merge
#   AUTOMERGE_DRY_RUN=1 scripts/automerge.sh SHA   say what would be done
#
# Merged only when all of this holds:
#   - an open pull request has SHA as its head, for the default branch;
#   - it is not a draft: a draft is how a pull request is held back;
#   - its branch is not improve/*: the self-improvement skill's changes are the owner's;
#   - its branch is in this repository and the owner opened it: never a fork, a bot or
#     someone else (the repository is public);
#   - it changes, moves or removes nothing in .github/, this rule or the agents'
#     permissions (.claude/settings.json): what "green" means, what holds a write token
#     and what an agent may do unasked stay with the owner. The tasks CI runs
#     (mise.toml, scripts/) are not held back: most work touches them;
#   - every workflow run of the commit succeeded, the one named `ci` among them.
# Needs gh, jq, GH_TOKEN and GITHUB_REPOSITORY.
set -euo pipefail

sha="${1:?usage: scripts/automerge.sh SHA}"
repo="${GITHUB_REPOSITORY:?}"
skip() {
  echo "automerge: not merged: $*"
  exit 0
}

pr="$(gh api "repos/$repo/commits/$sha/pulls" |
  jq -c --arg sha "$sha" 'map(select(.state == "open" and .head.sha == $sha)) | .[0] // empty')"
[ -n "$pr" ] || skip "no open pull request has $sha as its head"
field() { jq -r "$1" <<<"$pr"; }
number="$(field .number)"
base="$(field .base.ref)"
[ "$base" = "$(field .base.repo.default_branch)" ] || skip "#$number is not for the default branch"
[ "$(field .draft)" = false ] || skip "#$number is a draft"
[ "$(field .head.repo.full_name)" = "$repo" ] || skip "#$number comes from another repository"
[ "$(field .user.login)" = "${repo%%/*}" ] || skip "#$number was not opened by the owner"
case "$(field .head.ref)" in improve/*) skip "#$number is a self-improvement change" ;; esac

# A moved file is listed under its new name: its old one counts too.
files="$(gh api --paginate "repos/$repo/pulls/$number/files?per_page=100" --jq '.[] | .filename, (.previous_filename // empty)')"
# GitHub lists 3000 files at most: beyond, a held path could go unseen.
[ "$(wc -l <<<"$files")" -lt 3000 ] || skip "#$number changes too many files to check"
held="$(grep -E '^(\.github/|scripts/automerge|\.claude/settings\.json$)' <<<"$files" | head -3 | tr '\n' ' ' || true)"
[ -z "$held" ] || skip "#$number changes what only the owner merges: $held"

runs="$(gh api "repos/$repo/actions/runs?head_sha=$sha&per_page=100" |
  jq -c '[.workflow_runs[] | select(.event == "pull_request")]')"
[ "$(jq '[.[] | select(.name == "ci")] | length' <<<"$runs")" -gt 0 ] || skip "#$number: ci has not run on $sha"
red="$(jq -r '[.[] | select(.status != "completed" or .conclusion != "success") | .name] | unique | join(", ")' <<<"$runs")"
[ -z "$red" ] || skip "#$number: not green: $red"

if [ -n "${AUTOMERGE_DRY_RUN:-}" ]; then
  echo "automerge: would merge #$number at $sha"
  exit 0
fi
# `sha`: only if the head is still the commit that was checked.
gh api -X PUT "repos/$repo/pulls/$number/merge" -f merge_method=merge -f sha="$sha" --jq .message
gh api -X DELETE "repos/$repo/git/refs/heads/$(field .head.ref)" >/dev/null 2>&1 ||
  echo "automerge: the merged branch was not deleted"
# A merge made with a workflow's token starts no workflow: start those of the default branch.
for workflow in ci.yml docs.yml; do
  gh api -X POST "repos/$repo/actions/workflows/$workflow/dispatches" -f ref="$base" >/dev/null
done
echo "automerge: merged #$number at $sha"
