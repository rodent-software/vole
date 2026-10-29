---
title: "Write only the part of a metadata tree that changed"
state: merged
author: keenan
base: main
head: e4be104b377627630497d737667c2854a9aa4310
head_ref: metadata-write-cost
closes:
  - 01M64NB4K069CC1V1YZH6890XF
created: 2026-10-29T20:41:32Z
merged_base: e5478085e5b53a2892d0649d6f07c6f0a5653378
merged_head: d61054ae14af92359ecd36b6f8d352f622dbdd7e
merged_by: keenan
merged_at: 2026-10-29T20:49:41Z
---
## Why

Metadata writes rewrote the whole `vole` branch, one blob and one directory at a time. At 959 files a create took about 12 seconds, and each CI run added seven files to that cost. #79 has the measurements and the Phase 0 spike that predicted it.

## What changed

- `FlatTree` reads the branch with one `git cat-file --batch` call and an `ls-tree -r -t` that also returns directory ids.
- `CommitFiles` hashes content in memory to find the paths that changed, then writes only those blobs and the directories above them. Everything else reuses the old blob and subtree ids.
- A write that changes no bytes leaves the tree id exactly as it was.
- The first commit on an empty ref still writes every blob: there is no old tree to reuse.

## Tests

- `TestBlobIDMatchesGit` pins the in-memory blob id against `git hash-object`.
- `TestBlobsBySHABinary` covers binary content, an empty blob, and duplicate requests through the batch reader.
- `TestCommitFilesIncrementalEdits` adds, changes, and deletes in one commit, checks the resulting files, and checks that an unrelated subtree id was reused.
- `TestCommitFilesReusesTreeWhenNothingChanged` pins the tree id for a no-op write.
- `TestCommitFilesStaysProportionalToTheChange` sets `GIT_TRACE` and fails if a one-file write on a 200-file tree starts more than 20 git processes. The old path started over 400.
- `BenchmarkCommitFilesOneFile` measures about 44 ms per one-file write on a 2,000-file tree, down from 26.8 s in the scale measurement on #79.

## Checks

- `go test ./...`
- `go test -race ./core/git ./metadata ./ci/runs ./client`
- `go vet ./...`
- `vole workflow check`
- `vole workflow run verify`: format, vet, build, govulncheck, packages, markdown links, and the race suite.

## Follow-ups

- #80 keeps machine-written run records from growing the tree that human writes walk.
- #81 removes the full index rebuild and validation that still follow a web write.
