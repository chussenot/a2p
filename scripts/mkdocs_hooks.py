"""MkDocs build hooks: keep the site faithful to docs/ as GitHub renders it.

docs/ is written to be read on GitHub as well as on the site. Two differences
between the renderers matter, and are fixed here rather than in the pages:

1. Heading anchors. Every cross-page `#anchor` was copied from GitHub, which
   keeps runs of hyphens (`## 6.2 Codes` is `#62-codes`, `## A -- B` is
   `#a----b`). MkDocs' default slugifier collapses and strips them, so the link
   would land on the page without scrolling to the heading. `github_slugify` is
   GitHub's algorithm, installed as the `toc` slugifier.

2. Links that leave docs/. Pages point at `../../scripts/` or
   `../../mise.toml`: right in a checkout, a 404 on a site built from docs/
   alone. `on_page_markdown` rewrites exactly those to the file on GitHub. A
   link that stays inside docs/ is left alone, so `strict` mode still checks it.

Adapted from the same hooks in chussenot/pact.
"""

from __future__ import annotations

import posixpath
import re
import unicodedata

REPO_URL = "https://github.com/chussenot/a2p"
# A published page describes the default branch, never a tag.
REPO_BRANCH = "main"
DOCS_DIR = "docs"

# `](target)`, the target possibly carrying a `#anchor`.
_MARKDOWN_LINK = re.compile(r"\]\((?P<target>[^)\s]+)\)")


def github_slugify(value: str, separator: str = "-") -> str:
    """GitHub's heading id for `value`.

    Lowercase; keep letters, digits, combining marks, spaces, hyphens and
    underscores; replace each space with `separator`. No collapsing and no
    stripping, which is exactly where MkDocs' default differs.
    """
    kept = [
        char
        for char in value.strip().lower()
        if char.isalnum() or char in " -_" or unicodedata.category(char).startswith("M")
    ]
    return "".join(kept).replace(" ", separator)


def on_config(config):
    """Install `github_slugify` as the `toc` extension's slugifier."""
    config["mdx_configs"].setdefault("toc", {})["slugify"] = github_slugify
    return config


def on_page_markdown(markdown, page, config, files):
    """Point links that leave docs/ at the repository on GitHub."""
    here = posixpath.dirname(page.file.src_path)

    def rewrite(match: re.Match) -> str:
        target, _, anchor = match.group("target").partition("#")
        if not target or "://" in target or target.startswith(("mailto:", "/")):
            return match.group(0)
        resolved = posixpath.normpath(posixpath.join(DOCS_DIR, here, target))
        inside = resolved == DOCS_DIR or resolved.startswith(DOCS_DIR + "/")
        # `..` means it left the repository too: nothing on GitHub to point at.
        if inside or resolved.startswith(".."):
            return match.group(0)
        kind = "tree" if target.endswith("/") or resolved == "." else "blob"
        suffix = f"#{anchor}" if anchor else ""
        return f"]({REPO_URL}/{kind}/{REPO_BRANCH}/{resolved}{suffix})"

    return _MARKDOWN_LINK.sub(rewrite, markdown)
