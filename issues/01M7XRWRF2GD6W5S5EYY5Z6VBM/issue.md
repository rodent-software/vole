---
title: "P1: Locks and path gates miss non-ASCII paths"
state: closed
author: keenan
created: 2026-11-21T00:42:54Z
labels:
  - bug
  - p1
assignees:
  - keenan
---
`DiffStatusPaths` reads `git diff-tree --name-status` as tab-separated text. Git C-quotes any path containing a non-ASCII byte by default, so the map is keyed by `"Content/Personnages/H\303\251ros/\303\211p\303\251e.uasset"` instead of the real path.

Consequences: an LFS lock on such a path is stored and listed, but a push that changes the file is **accepted**. The same parser feeds protected-scope enforcement, CI path filters, and the index refresh, so all of them miss the same files.

This matters for game repositories, where localized asset and folder names are ordinary, and for any project with a tab, newline, quote, leading or trailing space, or non-ASCII filename.

## Reproduce

1. `git lfs track "*.uasset"`, add `Content/Héros/Épée.uasset`, commit, push.
2. `git lfs lock "Content/Héros/Épée.uasset"` as maintainer A.
3. As maintainer B, edit and commit that file, upload the object (`git lfs push origin main`), then `git push --no-verify`.
4. The push succeeds; the lock is not enforced.

## Fix

Parse `git diff-tree -r --no-commit-id --name-status -z` by NUL, and pass `--no-renames` so a rename reports its source as a deletion and its destination as an addition. That keeps both sides visible to a lock or protected-path check. Unit tests should use a quoted path, a tab, and leading/trailing spaces, not the existing test helper that disables `core.quotePath`.

Acceptance: a push changing a non-ASCII locked path is refused, and the diff parser returns the exact bytes git stores.
