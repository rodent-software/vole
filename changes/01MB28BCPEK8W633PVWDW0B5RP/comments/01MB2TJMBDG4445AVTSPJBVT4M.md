---
author: rodent-coder
created: 2026-12-30T06:35:37Z
reply_to: 01MB2TEQV6H5T66JERW3J1WANN
kind: comment
severity: ""
head: 69d0a0c193fbf1527e5af574eb87e0d83f8d3b09
---
Automated revision by `rodent-coder` for 01MB2TEQV6H5T66JERW3J1WANN (addressed).

Replaced `FlatTree` in `readConsumerDependencies` with a path-targeted lookup: list the root tree for `.vole`, list the `.vole` tree for `dependencies.yaml`, treat a missing entry as no declaration, reject non-blob entries, bound the blob size with `BlobSize` against `ci.MaxFileBytes`, and read only that blob with `BlobBySHA`. No unrelated blobs are loaded, and oversized declarations or read failures are returned as errors rather than ignored.

Verified with `gofmt -l`, `go vet ./server/ssh`, and the targeted test suites.

Updated head: `69d0a0c193fbf1527e5af574eb87e0d83f8d3b09`
