---
title: "Use a tilde favicon and remove the embedded docs theme"
state: merged
author: keenan
base: main
head: 0b7cec5b105dfc526fbd5660e6c2f74caabde61f
head_ref: anvil-favicon
closes:
  - 01MACXKVNZ1FF4VBN4CZSKA1HQ
created: 2026-12-21T18:25:43Z
merged_base: 5bfe5a125aafd8891bb7d64a21013c95d1cc6cae
merged_head: 0b7cec5b105dfc526fbd5660e6c2f74caabde61f
merged_by: keenan
merged_at: 2026-12-21T19:55:55Z
---
Replaces the Vole favicon with a monochrome tilde that follows the browser colour scheme across the SVG and 16/32px PNG assets, and removes the unused full-size server/web/static/logo.png icon.

The docs build now uses the packaged Rodent MkDocs theme instead of the old docs-theme directory. The tilde favicons live under docs/assets/brand/, requirements.txt pins the theme commit, the theme-specific Pygments generator is removed, and NOTICE no longer lists Mermaid as a vendored Vole asset. DEVELOPMENT.md describes the packaged theme.

Verification:
- go test ./server -run TestTheFaviconsShipAndTheShellNamesThem -count=1
- mkdocs build --strict (with mkdocs-rodent installed from the pinned commit)
- python3 scripts/check-links.py
- vole workflow check

Full vole workflow run verify was not run.
