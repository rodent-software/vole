---
author: rodent-coder
created: 2026-12-30T06:33:30Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7674a730b4b8f7abfe398a8aded5d293b0b1aa8d
path: server/ssh/librarypin.go
side: new
line: 373
blob: 9a562e8a789281c4253d4c0294378f00dfc7a9b7
---
Automated review for head `7674a730b4b8` (Non-blocking).

`readConsumerDependencies` now distinguishes a missing declaration from a read error by calling `g.FlatTree(tip)`. `FlatTree` reads every blob in the consumer repository into memory (`flatTree` -> `BlobsBySHA`) with no size bound; `repo_max_bytes` defaults to 0 and individual blobs may be up to 100 MiB. `serveLibraryConsumers` invokes this for every readable repository, and `serveLibraryPinUpdate` invokes it on every proposal, so a consumer with large committed binaries makes listing/proposals very slow and can exhaust the shared server process's memory.

To fix the swallowed-error bug without loading unrelated blobs, check the tree for `.vole/dependencies.yaml` first (e.g. inspect the `.vole` tree with `LsTree`/`TreeOf`, returning not-found only when the entry is absent), then read only that blob with a size bound (e.g. `BlobSize` checked against `ci.MaxFileBytes` followed by `BlobAt`, or the streaming blob API), returning an error on actual read failures.
