#!/usr/bin/env bash
# The documentation gate (`mise run check-docs`; CI's docs workflow). It fails
# on what MkDocs' strict build does not catch:
#
#   1. Front matter. Every page under docs/, and README.md, opens with a YAML
#      front matter block carrying non-empty `title`, `description` and
#      `audience` keys.
#   2. Diátaxis. Every page sits in one of the four sections (tutorials/,
#      how-to/, reference/, explanation/) or is the home page, docs/index.md,
#      and every section opens with an index.md.
#   3. Navigation. mkdocs.yml's `nav` lists every page under docs/, and names
#      no page that does not exist. MkDocs reports an unlisted page only at
#      INFO, so without this check a new page silently misses the site.
#
# Dead links and stale anchors are the strict build's job (`mise run docs-build`).
# Generated or tool-owned Markdown outside docs/ (CHANGELOG.md, AGENTS.md,
# CLAUDE.md, openspec/, .beads/, .agents/) is not checked.
set -euo pipefail

cd "$(dirname "$0")/.."

failures=0
fail() {
  printf 'check-docs: %s\n' "$*" >&2
  failures=$((failures + 1))
}

SECTIONS="tutorials how-to reference explanation"

pages="$(find docs -type f -name '*.md' | sort)"

# 1. Front matter.
check_front_matter() {
  local file="$1" block key
  if [ "$(head -n 1 "$file")" != "---" ]; then
    fail "$file: no front matter (the first line must be ---)"
    return
  fi
  # The lines between the opening --- and the next one.
  block="$(awk 'NR == 1 { next } /^---$/ { exit } { print }' "$file")"
  if [ "$(awk 'NR > 1 && /^---$/ { found = 1; exit } END { print found + 0 }' "$file")" != 1 ]; then
    fail "$file: front matter is not closed by a --- line"
    return
  fi
  for key in title description audience; do
    if ! grep -Eq "^${key}:[[:space:]]*[^[:space:]]" <<<"$block"; then
      fail "$file: front matter has no non-empty '$key'"
    fi
  done
}
for file in README.md $pages; do
  check_front_matter "$file"
done

# 2. Diátaxis sections.
for file in $pages; do
  [ "$file" = docs/index.md ] && continue
  section="${file#docs/}"
  section="${section%%/*}"
  case " $SECTIONS " in
    *" $section "*) ;;
    *) fail "$file: outside the four Diátaxis sections ($SECTIONS); move it into the one whose question it answers" ;;
  esac
done
for section in $SECTIONS; do
  [ -f "docs/$section/index.md" ] || fail "docs/$section/index.md is missing: each section opens with an index page"
done

# 3. nav <-> files, both ways. The nav block runs from `nav:` to the next
#    top-level key; every *.md path in it is a page.
nav="$(awk '/^nav:/ { inside = 1; next } inside && /^[^[:space:]#]/ { exit } inside' mkdocs.yml \
  | grep -oE '[A-Za-z0-9_./-]+\.md' | sed 's#^#docs/#' | sort)"
missing_from_nav="$(comm -23 <(printf '%s\n' "$pages") <(printf '%s\n' "$nav"))"
missing_on_disk="$(comm -13 <(printf '%s\n' "$pages") <(printf '%s\n' "$nav"))"
duplicated_in_nav="$(printf '%s\n' "$nav" | uniq -d)"
for file in $missing_from_nav; do fail "$file is not in mkdocs.yml nav"; done
for file in $missing_on_disk; do fail "mkdocs.yml nav names $file, which does not exist"; done
for file in $duplicated_in_nav; do fail "mkdocs.yml nav lists $file more than once"; done

if [ "$failures" -gt 0 ]; then
  printf 'check-docs: %d problem(s)\n' "$failures" >&2
  exit 1
fi
printf 'check-docs: %d pages, front matter, sections and nav all consistent\n' "$(printf '%s\n' "$pages" | wc -l)"
