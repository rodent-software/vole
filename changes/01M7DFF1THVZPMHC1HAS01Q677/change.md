---
title: "Named release channels with a generic file route"
state: merged
author: keenan
base: main
head: 262e516e838cfc4b16b5d00fd98d5e4ef135aa85
head_ref: release-channels
closes:
  - 01M7BPHANWMSW5HK2GT0PY74QZ
created: 2026-11-14T16:50:17Z
merged_base: 4f8a3da8f7801735ab7ab719b3fda3f39cb7e070
merged_head: 262e516e838cfc4b16b5d00fd98d5e4ef135aa85
merged_by: keenan
merged_at: 2026-11-16T16:51:47Z
---
Implements #286. Builds on the file-tree storage from #285.

A channel is a mutable metadata pointer to one immutable annotated release:

- `channels/<name>.md` records the target tag, the tag object SHA, who moved it,
  when, and a short description. A rewritten tag no longer matches and is shown
  as dangling instead of silently followed.
- One target per channel; a release may be named by several channels. Moving a
  channel is a metadata commit, not a tag move, so it is history-visible and
  needs no re-signing.
- `vole release channel set|list|clear`; channel writes require maintain/admin
  at pre-receive and are audited as `channel.set` / `channel.clear`.
- `/<repo>/channels` lists the pointers, `/<repo>/channels/<name>` redirects to
  the target release, and `/<repo>/channels/<name>/<path...>` serves the target
  release's file tree.
- The tree route is generic: OID ETag, Range/HEAD, `octet-stream`, attachment,
  and `must-revalidate` for public repos; private repos get `no-store` and the
  same anonymous 404 as release artifacts. There is no apt, yum, deb, rpm, or
  repomd code in the server; a package layout is a directory in the release.
- The index gains a `release_channels` table with an incremental refresh, and
  release pages show the channels that currently point at them.

A typical package source becomes:

```sh
deb [signed-by=...] https://forge.example/repo/channels/stable/apt ./
```

where the tag workflow attached `apt/Packages`, `apt/InRelease`, and the `.deb`
files to the release, and a maintainer promoted it with
`vole release channel set stable v1.0.0`.

Tests cover the metadata round trip and validator, index moves and clears, the
maintain/admin gate and audit line, the channel page and tree downloads,
dangling targets, private-repo cache behavior, and the CLI end to end.

Verification: `vole workflow check` and `vole workflow run verify` (exit 0,
including the race suite).
