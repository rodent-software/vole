---
title: "Condense the README look inside section"
state: merged
author: keenan
base: main
head: 575c2b6fa086bf807d9773caf6c49fccdd4831ae
head_ref: readme-gallery
closes:
  - 01MA8HNA54GB77FB0T2T4VR3EY
created: 2026-12-20T01:39:45Z
merged_base: 97d4e8bdb89489cbc5a9d510a0ade71ebec2cf89
merged_head: 575c2b6fa086bf807d9773caf6c49fccdd4831ae
merged_by: keenan
merged_at: 2026-12-20T02:07:13Z
---
Follow-up to merged change #524.

## What changed

The combined three-panel screenshot gallery was too small to read at README width, and the issue panel did not fit the frame because its aspect ratio differed from the other panels.

Replace the “A look inside” image gallery with a short paragraph linking to the documentation pages for issues, change requests, workflows, releases, and images. Those pages carry the full-resolution screenshots. The README header collage and one-binary diagram remain.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- Confirmed all five documentation links return HTTP 200.
