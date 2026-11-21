---
title: "Make LFS work for game engine repositories"
state: merged
author: keenan
base: main
head: 73f6a9f92b7474e9a62821656cb1baf8a3bac24f
head_ref: lfs-game-engine-support
closes:
  - 01M7XRWRF2GD6W5S5EYY5Z6VBM
  - 01M7XRX2XF18P7KRF83PABDA5R
created: 2026-11-21T00:43:50Z
merged_base: 3b2bcc30534f24b4628b6365e69dcb9065115065
merged_head: fc5481e3e41a57dfeae310da37b15bcf21440a46
merged_by: keenan
merged_at: 2026-11-21T03:28:39Z
---
A spike against real `git-lfs` 3.7.1 and representative Godot, Unity, and Unreal repositories found that the basic push/clone contract works — including an 8 MiB asset, engine text sidecars (`.import`, `.meta`, `.uproject`), `git lfs migrate import`, the raw-binary warning, and locks over SSH. Three things did not.

## Path gates missed non-ASCII names (#339)

`DiffStatusPaths` parsed `git diff-tree --name-status` as tab-separated text. Git C-quotes non-ASCII names, so a lock on `Content/Héros/Épée.uasset` was stored and listed but never matched against a push. Protected scopes, CI path filters, and the index refresh read the same map.

The fix parses `-z` NUL records and passes `--no-renames`, so a rename reports both its source (deletion) and destination (addition). New unit tests use the names that trigger quoting and tab ambiguity; the old helper set `core.quotePath=false` and would not have caught it.

## Release archives held pointers (#341)

`git archive` runs in the bare server repository, which has no `filter.lfs.smudge`, so pointer blobs were copied verbatim. A source archive of a game project was not usable.

`ArchiveResolvingLFS` streams git's uncompressed tar through a rewrite: a small regular file that parses as a pointer is replaced by the object from the repository's LFS namespace, and `.tar.gz` is compressed in process. Non-pointer files stream through, including files larger than the pointer cap that begin with the same version line. A missing object fails the archive and is logged. The archive ETag gains a version suffix so a cached pointer tarball is revalidated.

## Documentation

`docs/lfs.md` suggested cloning over HTTPS and then running `git lfs lock`, but git-lfs asks the remote for the locking API and Vole offers it only over SSH. The page now says which clone supports locking, and notes that archives include LFS contents.

## Tests

`server/lfs_games_test.go` models the engine layouts above and uses the real git-lfs client; it skips when git-lfs is absent, like the existing LFS tests. Unit tests cover the diff parser and the archive rewrite, and the release integration test checks both archive formats.

Web raw/blob views still serve pointers; that is #340 and is deliberately not in this change.
