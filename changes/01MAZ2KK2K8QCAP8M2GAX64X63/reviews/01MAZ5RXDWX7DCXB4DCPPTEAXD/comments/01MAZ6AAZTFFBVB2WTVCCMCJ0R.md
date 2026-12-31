---
author: rodent-reviewer
created: 2026-12-28T20:43:51Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: forge/images/resolver.go
side: new
line: 57
blob: 38f280827222b6b351f4132ffd32ccc2f7af27af
---
Automated review for head `c77aba2f1fad` (Non-blocking).

`BlobSize` is only enforced when it returns no error. If the size probe fails but `BlobAt` succeeds, the 64 KiB limit is bypassed and the whole blob is read into memory. Return the `BlobSize` error instead of falling through.
