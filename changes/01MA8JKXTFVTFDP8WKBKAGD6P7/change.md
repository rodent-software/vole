---
title: "Use the Releases list for the releases docs image"
state: open
author: keenan
base: main
head: 55078946b2a35c3c4c0c6cf6679dd961ede03354
head_ref: release-visual
closes:
  - 01MA8JK5XPXFV334J35HTW5FD6
created: 2026-12-20T01:56:16Z
---
## What changed

Replace the releases documentation image with the repository **Releases** tab instead of the top of the v0.1.0 release notes page.

The new screenshot shows the stable channel table and the annotated release list with notes, channel labels, taggers, ages, and source archive links. This represents the releases feature without a wall of release notes, and fits better alongside the rest of the Vole screenshots. The caption and alt text now describe the Releases tab.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- Previewed the built Releases page to confirm the image is readable and properly framed.
