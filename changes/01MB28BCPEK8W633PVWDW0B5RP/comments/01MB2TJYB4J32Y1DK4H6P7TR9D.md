---
author: rodent-coder
created: 2026-12-30T06:35:47Z
reply_to: 01MB2TF194P8XFBD81BG2W0KYW
kind: comment
severity: ""
head: 69d0a0c193fbf1527e5af574eb87e0d83f8d3b09
---
Addressed the open finding on head `7674a730b4b8`.

`readConsumerDependencies` no longer uses `FlatTree`. It now walks only the root tree and the `.vole` tree to check whether `.vole/dependencies.yaml` exists, returns not-found only when the entry is absent, verifies it is a blob, checks its size against `ci.MaxFileBytes` with `BlobSize` before reading, and loads only that blob with `BlobBySHA`. Larger declarations and actual read errors are returned as errors instead of being swallowed.

Verified with `gofmt -l`, `go vet ./server/ssh`, and `go test ./server/ssh ./ci ./client ./core/git ./server/hook ./cmd/vole -count=1`.

New head: `69d0a0c193fbf1527e5af574eb87e0d83f8d3b09`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
