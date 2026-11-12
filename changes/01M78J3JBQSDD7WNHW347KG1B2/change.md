---
title: "Rebuild the docs as a MkDocs site"
state: merged
author: keenan
base: main
head: 1f8afe73515d58c14774878f30f33bfe318d0c3b
head_ref: docs/mkdocs-site
created: 2026-11-12T19:00:14Z
merged_base: 7c02af12901dbbdbfffcb1053216aa22780a12ad
merged_head: 1f8afe73515d58c14774878f30f33bfe318d0c3b
merged_by: keenan
merged_at: 2026-11-12T20:04:32Z
---
The docs were an mdBook site with a stock theme. This rebuilds them with MkDocs and a local theme, so the published guides use the same Everforest dark/medium palette, fonts, and page chrome as the forge.

## What changed

- `mkdocs.yml` replaces `book.toml` and the mdBook `SUMMARY.md`: the contents order is now the `nav`, `docs/README.md` is `docs/index.md` so it serves at `/`, and fenced code is highlighted through Pygments.
- `docs-theme/` is a complete local theme: the top bar and brand, sidebar, "On this page" column, pager, 404 page, search palette, mobile navigation drawer, code-copy buttons, and the responsive layout. The header and footer follow the docs grid width, so the brand lines up with the sidebar and search with the TOC.
- The Everforest tokens come from `server/web/static/everforest.css`; the typography and layout tokens follow `server/web/static/vole.css`. The fonts, brand mark, and favicons are copied from `server/web/static/` because `vole pages deploy` skips symlinks.
- `requirements.txt` pins the docs toolchain. `scripts/gen-pygments-css.py` regenerates the syntax-token stylesheet.
- The deployment guides are consolidated into `docs/deploy/index.md`, with new `install.md` and `quickstart.md` entry points and updated cross-links through the reorganized tree.
- `verify` now builds the docs with `mkdocs build --strict`; the verify image carries `python3-venv` for that step. `DEVELOPMENT.md` documents the local build and preview.

## Checks

- `mkdocs build --strict` passes locally and in the verify image.
- `python3 scripts/check-links.py` passes.
- `./vole workflow check` passes.
- A built-HTML audit found no broken relative links or heading fragments across all generated pages.
- `./vole workflow run verify` stops at the pre-existing `govulncheck` finding GO-2026-6859 in the Go 1.27.3 standard library, before the docs step. That is unrelated to this branch; the docs step was run separately in the same image and passed.
