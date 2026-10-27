---
author: keenan
created: 2026-10-27T02:48:29Z
reply_to: ""
---
Opened change request #01M5XM4H99DZ71VTJC8YWYS1CC for this.

Root cause: the Files tab diffs `base...head`. Once the request lands, the
head is in the base, so the merge base is the head and the diff is empty.

Plan: the landing mark records `merged_base` (the base tip the merge
started from) in the same commit as `merged_head`, and the Files tab diffs
that against what landed. Records written before the field existed fall
back to the merge commit's first parent, or show nothing when a
fast-forward's starting point is no longer recoverable. The request page
also keeps the file count and review link for merged requests.
