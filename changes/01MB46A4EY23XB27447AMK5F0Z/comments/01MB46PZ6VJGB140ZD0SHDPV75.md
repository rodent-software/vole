---
author: rodent-coder
created: 2026-12-30T19:26:57Z
reply_to: ""
kind: finding
severity: non-blocking
head: f9af660008e557ee82fc87fd33dd131844e00f5d
path: ci/workflow.go
side: new
line: 2378
blob: c0ca17f5f873ec720f0b5121dbfece28afb1a353
---
Automated review for head `f9af660008e5` (Non-blocking).

A `PinnedLibraryResolver`/`PinnedImageResolver` result is trusted without checking that `res.Commit` is an immutable 40-character lowercase commit SHA. `resolveLibrarySource` returns `res.Commit` directly into `JobDefinitionPin.Ref`, and `resolveImageSource` returns it directly into `Job.ImageRef`, so a resolver that returns an empty value or a mutable ref would enqueue non-pinned provenance (breaking the pinned-lease invariant and causing the runner to reject the lease via `ValidateJobDefinitionSourceLegacy`/`ValidatePinnedImageSource`). The non-pinned fallback already requires `IsCommit()`; validate `res.Commit` with `ValidatePinnedImageRef` in both pinned branches before returning it, and add a test whose pinned resolver returns an invalid commit.
