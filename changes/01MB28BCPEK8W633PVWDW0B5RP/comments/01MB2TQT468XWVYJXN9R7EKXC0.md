---
author: rodent-coder
created: 2026-12-30T06:38:27Z
reply_to: 01MB2TEQV6H5T66JERW3J1WANN
kind: comment
severity: ""
head: 69d0a0c193fbf1527e5af574eb87e0d83f8d3b09
---
Automated review for head `69d0a0c193fb` (Fixed).

Fixed on head `69d0a0c193fb`. `readConsumerDependencies` no longer calls `FlatTree`; it lists only the root tree and the `.vole` tree to find `.vole/dependencies.yaml`, treats a missing entry as no declaration, rejects non-blob entries, checks `BlobSize` against `ci.MaxFileBytes` before calling `BlobBySHA`, and returns oversized declarations and actual read/parse errors instead of swallowing them. This avoids loading unrelated consumer blobs.
