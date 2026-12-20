---
title: "Restructure the README around why Vole matters"
state: merged
author: keenan
base: main
head: caebb7108561e63a3c277600c0dc34fbdfc9bb9a
head_ref: readme-restructure
closes:
  - 01MA8KPSM61BMHNPKBAHBRNJKS
created: 2026-12-20T02:15:36Z
merged_base: 51b841353a24957304b981c110a4bc816f377130
merged_head: caebb7108561e63a3c277600c0dc34fbdfc9bb9a
merged_by: keenan
merged_at: 2026-12-20T02:18:28Z
---
## What changed

Restructure the README so it sells Vole as well as it explains it:

- lead with the tagline, product collage, a clear definition, and three reasons to care (Git-native project history, one binary with embedded SQLite, and testing the exact merge result that lands);
- add an immediate **Get started** call to action for Install, Quickstart, and Deploy on Linux;
- explain Paca on first use and frame the separate runner as isolated CI execution rather than an asterisk on the one-binary story;
- keep one strong product screenshot in **A look inside** — the merged change #519 review with linked issues, approvals, and verify checks — and link to the full docs pages for issues, change requests, workflows, releases, and images;
- condense identity and scope, and add an install row to **Start here**.

This supersedes the links-only look-inside treatment from #526, which was shorter but removed too much visual proof.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` and `git diff --check` passed.
- Checked every external docs link in the README returns HTTP 200.
- `docs/assets/header.webp`, `docs/assets/diagrams/one-binary.webp`, and `docs/assets/screenshots/change-review.webp` exist on `main`.
