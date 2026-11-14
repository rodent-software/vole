---
title: "Release artifacts as validated file trees"
state: closed
author: keenan
created: 2026-11-14T00:15:19Z
assignees:
  - keenan
---
Release artifacts are flat: `metadata.ValidReleaseName` rejects `/` and
`releases/<tag>/<name>` holds one path segment per file. That is enough for a
binary and a `.deb`, but not for a package layout such as `apt/Packages`,
`yum/repodata/repomd.xml`, or any future static registry. A release should be
able to carry a file tree.

## Scope

Make a release artifact's identity a validated, slash-separated path relative to
`releases/<tag>/`:

- `releases/<tag>/apt/Packages`, `releases/<tag>/yum/repodata/repomd.xml`.
- Flat names remain valid one-segment paths, so every existing release, pointer,
  URL, and test keeps working. No migration.
- Validation: no empty, `.` or `..` segments; no backslash, NUL or control
  characters; per-segment and total length bounds; a path may not also be a
  prefix of another path (no file-and-directory collision).
- `vole release attach` accepts a directory and preserves its relative paths.
  A plain file keeps today's base-name behavior.
- Run artifacts use the same path identity, so a tree may contain the same base
  name in different directories. The run and release download routes accept a
  nested path; `Content-Disposition` still uses the base name.
- Immutability is per path: a path cannot be removed or re-pointed at different
  bytes after publication; adding paths remains allowed.
- The metadata branch layout and validator, the index rows, the release page,
  the CLI, the agent's artifact publishing, and the docs all handle paths.

## Non-goals

- No `/apt`, `/yum`, `deb`, `rpm`, `repomd`, or other package-manager-specific
  code in the forge. This change only makes the storage and download layer generic.
- No server-side metadata generation or signing.
- No upload-based package registry.

## Acceptance criteria

- [ ] `vole release attach v0.2.0 dist` publishes `dist/`'s relative tree;
      `vole release attach v0.2.0 dist/vole.deb` still publishes `vole.deb`.
- [ ] Traversal, empty segments, backslashes, control characters, oversized
      paths, duplicate paths, and file/prefix conflicts are refused before upload.
- [ ] A published path cannot be deleted or re-pointed; adding a path is allowed.
- [ ] `GET /<repo>/releases/<tag>/artifacts/<path...>` serves nested paths with
      the existing ETag, Range, visibility, content-type, and download-name rules.
- [ ] Run artifact URLs and release artifact URLs both accept nested paths.
- [ ] Existing flat releases and URLs are unchanged.
- [ ] `vole workflow check` and `vole workflow run verify` pass.
