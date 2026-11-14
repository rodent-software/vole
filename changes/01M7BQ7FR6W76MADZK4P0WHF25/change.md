---
title: "Release artifacts as file trees"
state: merged
author: keenan
base: main
head: 4f8a3da8f7801735ab7ab719b3fda3f39cb7e070
head_ref: release-file-trees
closes:
  - 01M7BPH6RRPK2934FCHVJPQNGY
created: 2026-11-14T00:27:29Z
merged_base: 6d574becea8dcf72139479270da7c417ec5330de
merged_head: 4f8a3da8f7801735ab7ab719b3fda3f39cb7e070
merged_by: keenan
merged_at: 2026-11-14T16:41:02Z
---
Implements #285.

Release attachments and run outputs are now validated, slash-separated paths
instead of one filename. A flat name remains a one-segment path, so existing
releases, pointers, URLs, and `dist/*` workflows are unchanged.

- `metadata`: path validation shared through `internal/artifactpath`, recursive
  listing/loading, nested pointer checks, and a refusal for a tag containing
  `/` that would make the tag/path boundary ambiguous.
- `vole release attach <tag> <dir>` publishes the directory's tree relative to
  that directory; a plain file keeps its base name.
- Workflow matches publish relative to the declaration's static root, so
  `dist/*` stays flat and `dist/*/*` keeps one level (`apt/Packages`). Run and
  release download routes accept nested paths.
- `Content-Disposition` still saves the base name; ETag, Range, visibility, and
  the public/private rule are unchanged.
- Release pages and the index carry paths; the release immutability check is
  per path, so a published path cannot be removed or re-pointed.
- Tests cover the path grammar, nested metadata round trips, CLI tree
  collection, agent tree expansion, and nested release/run downloads.

Verification: `vole workflow check` and `vole workflow run verify` (exit 0,
including the race suite).

This is the storage layer that #286 builds on; the channel route can serve a
release tree only after this lands.
