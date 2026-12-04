---
title: "P2: README header image 404s on main"
state: closed
author: keenan
created: 2026-12-04T17:50:55Z
labels:
  - bug
  - p2
assignees:
  - keenan
---
The repository front page on `main` shows a broken image at the top of the
README. `README.md` points at `docs-theme/assets/vole-folio-header.webp`, which
no longer exists; #425 moved the file to `docs/assets/vole-folio-header.webp`
but left the link behind.

    $ curl -o /dev/null -s -w '%{http_code}\n' \
        https://rodent.software/vole/raw/main/docs-theme/assets/vole-folio-header.webp
    404

    $ curl -o /dev/null -s -w '%{http_code} %{content_type}\n' \
        https://rodent.software/vole/raw/main/docs/assets/vole-folio-header.webp
    200 image/webp

The asset and the server are both fine: `.webp` is in `imageTypes`, so the file
is served as `image/webp` and would render if the link pointed at it.

## Cause

`ac2d364` ("Keep the header image under docs/assets, not the theme") moved the
file with `git mv`, which stages itself, and edited the link with `sed`, which
does not. The commit therefore carried the rename without the link update, and
the edit stayed unstaged in the worktree. Checks were run on that worktree, where
the link was correct, rather than on the commit, so they passed.

## Fix

Update the link to `docs/assets/vole-folio-header.webp`. Nothing else changes.

## Why it reached main

Two things to settle separately, neither part of this fix:

- `scripts/check-links.py` does catch this. Run against `origin/main` it exits 1
  with `./README.md: docs-theme/assets/vole-folio-header.webp`, so the `verify`
  run on the pushed tip would have failed. The lesson on the authoring side is to
  run the checks on the commit, not on a dirty worktree.
- #425 was merged with `approved: (none)` and both of its runs still `queued`.
  Whether the landing gate is meant to allow that is an instance-policy question,
  not something this change should decide.

## Acceptance criteria

- The front page of the repository renders the banner.
- `python3 scripts/check-links.py` passes on the merged tree.
