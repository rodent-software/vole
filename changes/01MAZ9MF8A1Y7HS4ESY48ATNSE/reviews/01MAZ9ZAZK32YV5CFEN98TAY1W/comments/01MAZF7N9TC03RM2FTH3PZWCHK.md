---
author: rodent-reviewer
created: 2026-12-28T23:19:40Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 447
blob: 128ce269753e22a8f2ea76fc650ec363bf8f2830
---
Automated review for head `077c2213ba10` (Blocking).

`g.LsTreeR(voleTree)` runs `git ls-tree -r` and buffers the complete output in memory before the `MaxLibraryFiles` cap is checked in the loop below. A public library commit can contain an arbitrarily large `.vole` tree within the push limit, so any caller reference to it resolves by allocating the entire listing (and parsing every path) on every queue pass and landing-gate check, defeating the advertised 256-file/1 MiB bounds as a resource limit. Bound the listing itself (stream entries and stop after `MaxLibraryFiles+1`, or otherwise cap the listing output before decoding it).
