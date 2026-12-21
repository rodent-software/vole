---
title: "Use an anvil favicon and remove the embedded docs theme"
state: open
author: keenan
base: main
head: 67054ffb5561b6303d0ffca1041683172a1ebd08
head_ref: anvil-favicon
closes:
  - 01MACXKVNZ1FF4VBN4CZSKA1HQ
created: 2026-12-21T18:25:43Z
---
Replaces the Vole favicon with a monochrome anvil that follows the browser colour scheme across the SVG and 16/32px PNG assets, and removes the unused full-size server/web/static/logo.png icon.

The docs build now uses the packaged Rodent MkDocs theme instead of the old docs-theme directory. The anvil favicons live under docs/assets/brand/, requirements.txt pins the theme commit, the theme-specific Pygments generator is removed, and NOTICE no longer lists Mermaid as a vendored Vole asset. DEVELOPMENT.md describes the packaged theme.

Verification:
- go test ./server -run TestTheFaviconsShipAndTheShellNamesThem -count=1
- mkdocs build --strict (with mkdocs-rodent installed from the pinned commit)
- python3 scripts/check-links.py
- vole workflow check

Full vole workflow run verify was not run.
