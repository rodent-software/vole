---
author: rodent-reviewer
created: 2026-12-28T22:48:05Z
reply_to: ""
path: ci/library.go
side: new
line: 257
blob: b25231460f20f46a14058cd60a5be04aaded86b8
---
Automated review for head `e813a92a9d96` (Blocking).

`cases.Fold()` does not match Windows NTFS case-insensitive comparison for U+0131 (`ı`). Windows uses simple uppercase mapping where `ı` uppercases to `I`, while `cases.Fold()` leaves `ı` unchanged. A library containing both `.vole/agents/i.sh` and `.vole/agents/ı.sh` therefore passes validation, but on a Windows runner both resolve to the same file and `MaterializeLibrary` overwrites one with the other while the recorded `LibraryDigest` still describes two distinct files. This defeats the collision guarantee and can cause a workflow to execute bytes from a different path than reviewed. Include a Windows-uppercase key alongside the full case-folded key, and add a regression test covering `ı` versus `i`.
