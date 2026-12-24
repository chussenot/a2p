---
title: Write documentation
description: Add or change a documentation page - pick the Diátaxis section, write the front matter, register it in the navigation, run the gates, publish.
audience: contributors
---

# Write documentation

All documentation lives in `docs/`, sorted on the four [Diátaxis](https://diataxis.fr/)
sections. The site is built with MkDocs and the Material theme.

## 1. Pick the section

A page answers exactly one kind of question:

| Section | The reader asks | Write |
|---|---|---|
| `docs/tutorials/` | "I am new: walk me through it" | numbered steps, a result to check at each, no theory |
| `docs/how-to/` | "How do I do this?" | the steps for one task, for a reader who already decided |
| `docs/reference/` | "What are the facts?" | one entry per thing, a repeatable shape, no argument |
| `docs/explanation/` | "Why is it like this?" | the trade-off, the rejected alternative, the evidence |

When a change needs two kinds of content, write two pages and link them. The
[docs-curator agent](#let-the-docs-curator-agent-do-it) applies the same rules.

## 2. Write the front matter

Every page, and `README.md`, opens with:

```yaml
---
title: Cut a release
description: One sentence saying what the page gives the reader.
audience: contributors
---
```

`audience` is who the page is for: `users`, `contributors`, `maintainers` or
`everyone`, or a comma-separated list of them.

## 3. Register the page

Add it to `nav` in [`mkdocs.yml`](../../mkdocs.yml), under its section, and link
it from the section's `index.md`.

## 4. Run the gates

```bash
mise run check-docs   # front matter, sections, nav <-> files
mise run docs-build   # strict build: dead links and stale anchors fail
mise run docs-serve   # optional: preview at http://127.0.0.1:8000/a2p/
```

Links between pages are relative (`../reference/cli.md#exit-codes`) so they work on
GitHub too. A link to a file outside `docs/` (`../../mise.toml`) is rewritten to the
file on GitHub when the site is built.

## Let the docs-curator agent do it

In Claude Code, after a change a reader could notice:

```text
Use the docs-curator agent to bring the documentation in step with this change.
```

The agent ([`.claude/agents/docs-curator.md`](../../.claude/agents/docs-curator.md))
decides whether anything needs documenting, places it in the right section, keeps
front matter and navigation consistent, and runs both gates.

## Publishing

`.github/workflows/docs.yml` runs both gates on every pull request, and on `main`
builds the site and deploys it to GitHub Pages at
<https://chussenot.github.io/a2p/>.

Until Pages is enabled, the workflow builds the site, publishes nothing and says so in
a warning on the run. Pages must be enabled once, by a repository admin: **Settings → Pages → Build and
deployment → Source: GitHub Actions**. On a private repository this needs a paid
GitHub plan, and the published site is public unless the organisation uses
GitHub Enterprise Cloud's private Pages.
