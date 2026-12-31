---
author: rodent-reviewer
created: 2026-12-28T22:48:14Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 229
blob: b25231460f20f46a14058cd60a5be04aaded86b8
---
Automated review for head `e813a92a9d96` (Blocking).

`isWindowsReservedPathComponent` only recognizes `COM1`-`COM9` and `LPT1`-`LPT9` with ASCII digits. Windows also treats the superscript characters `¹`, `²` and `³` as digits in reserved device names, so paths such as `.vole/COM¹` or `.vole/LPT²` pass validation. On a Windows runner, `MaterializeLibrary` will then attempt to create or open a reserved device name rather than a normal file, causing materialization failure or unintended device access. Normalize superscript digits before the device-name check, or reject them explicitly, and test a superscript case.
