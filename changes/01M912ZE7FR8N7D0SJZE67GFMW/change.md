---
title: "Fix the README header image path"
state: merged
author: keenan
base: main
head: 3d0e3b9a32248026aad14e11bf5dc4e59a338063
head_ref: fix-readme-header-path
closes:
  - 01M912WED9S6M3FGTVGN26YK39
created: 2026-12-04T17:52:33Z
merged_base: ac2d364f772f24784b5accdb28b895dfec274dbf
merged_head: 3d0e3b9a32248026aad14e11bf5dc4e59a338063
merged_by: keenan
merged_at: 2026-12-04T18:00:11Z
---
Fixes the broken image on the front page, described on #426.

#425 moved the asset from `docs-theme/assets/` to `docs/assets/` in `ac2d364`,
but that commit carried only the rename. `git mv` stages itself; the `sed` that
rewrote the link does not, so the edit stayed in the worktree and the commit
shipped a path the repository no longer has. `docs-theme/assets/…` returns 404
and `docs/assets/…` returns 200 `image/webp`, so the file and the server were
never the problem.

## Verification

- `python3 scripts/check-links.py` — passes. On `origin/main` it fails with
  `./README.md: docs-theme/assets/vole-folio-header.webp`, which is the exact
  regression.
- `vole workflow run verify` — passed on this commit, run with a clean worktree
  so the checks saw the committed tree rather than the edited one.

The earlier tip passed its checks because they ran before the commit, on a
worktree where the link was correct. That ordering was the mistake; nothing in
this change adjusts the checks themselves.
