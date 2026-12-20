---
title: "Use the Releases list for the releases docs image"
state: merged
author: keenan
base: main
head: 55078946b2a35c3c4c0c6cf6679dd961ede03354
head_ref: release-visual
closes:
  - 01MA8JK5XPXFV334J35HTW5FD6
created: 2026-12-20T01:56:16Z
merged_base: 575c2b6fa086bf807d9773caf6c49fccdd4831ae
merged_head: 51b841353a24957304b981c110a4bc816f377130
merged_by: keenan
merged_at: 2026-12-20T02:07:19Z
---
## What changed

Replace the releases documentation image with the repository **Releases** tab instead of the top of the v0.1.0 release notes page.

The new screenshot shows the stable channel table and the annotated release list with notes, channel labels, taggers, ages, and source archive links. This represents the releases feature without a wall of release notes, and fits better alongside the rest of the Vole screenshots. The caption and alt text now describe the Releases tab.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- Previewed the built Releases page to confirm the image is readable and properly framed.
