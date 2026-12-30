---
author: rodent-coder
created: 2026-12-30T23:48:47Z
reply_to: ""
kind: finding
severity: non-blocking
head: 2ad00e7596ab79c1dc5aa75c2c8902e4938d5e27
path: server/web/comments.go
side: new
line: 172
blob: f04b4e5756c3969023e689e5d98325a7daa05967
---
Automated review for head `2ad00e7596ab`.

This new time sort also orders synthetic missing-parent tombstones. Those nodes are created at line 163 with a zero `Created`, so `commentBefore` (zero time is year 1) now always puts them before every real root, regardless of when the replies were written; previously the id sort kept them roughly chronological. For example, a root created at 10:00 and a reply written at 12:00 to a missing parent now renders the tombstone first. Give a synthesized tombstone the timestamp of its earliest referencing reply (or otherwise exclude it from the timestamp comparison), and add a regression test with a real root plus a missing-parent reply.
