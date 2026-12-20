---
title: "Condense the README look inside section into one gallery"
state: open
author: keenan
base: main
head: 654b94b3f1a2cea50bc5d4e5ed145a407e9cbac3
head_ref: readme-gallery
closes:
  - 01MA8HNA54GB77FB0T2T4VR3EY
created: 2026-12-20T01:39:45Z
---
Follow-up to merged change #524.

## What changed

Replace the three stacked screenshots and captions under “A look inside” with one compact 1440×420 gallery image (`docs/assets/screenshots/gallery.webp`) and a single caption. The gallery shows the issue, workflow run, and release pages side by side in the same Forge framing as the README header.

The individual screenshots remain in `docs/assets/screenshots/` and are still used by the documentation pages.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- Previewed the README in a local Vole instance; the gallery loads with its alt text preserved.
