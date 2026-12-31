---
author: rodent-reviewer
created: 2026-12-28T20:43:58Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: client/image.go
side: new
line: 79
blob: d4bff22687c7021d78d7bc9929969b01fff62513
---
Automated review for head `c77aba2f1fad` (Non-blocking).

The local sibling-repository path reads the blob with `BlobAt` without checking `BlobSize` first (unlike the server resolver), so an oversized `.vole/images/*.yaml` is fully allocated before `ParseImage` rejects it. Check the blob size and enforce `ci.MaxImageFileBytes` before reading.
