---
title: "P2: Release source archives contain LFS pointer files"
state: closed
author: keenan
created: 2026-11-21T00:43:05Z
labels:
  - bug
  - p2
assignees:
  - keenan
---
A release source tarball is generated with `git archive` from the bare server repository. That repository has no `filter.lfs.smudge` (deliberately: serving an archive must not depend on the git-lfs binary fetching from the instance), so pointer blobs are copied verbatim.

For a Godot, Unity, or Unreal project the result is a source archive full of 130-byte pointer files where textures, meshes, and levels should be. The release page currently carries a warning saying so; a warning is not a usable archive.

## Fix

Stream the tar through a rewrite that parses each small regular file as an LFS pointer and replaces it with the object from the repository's LFS namespace. Compress `.tar.gz` in process so the rewrite sees every entry, and bump the archive ETag version so a cached pointer tarball is not served after the fix. A pointer whose object is missing should fail the archive (and be logged) rather than silently ship a pointer.

Acceptance: `/releases/<tag>/archive.tar` and `.tar.gz` contain the stored bytes for LFS-tracked files; non-pointer files, prefixes, empty files, and files larger than the pointer cap pass through unchanged; unit and release tests cover all of it.
