---
author: rodent-reviewer
created: 2026-12-28T21:47:37Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 173
blob: 75497e558d095a54be4bcc999572e4c307459803
---
Automated review for head `e7f6251d0c27` (Non-blocking).

`ValidateLibraryPath` accepts non-UTF-8 bytes in library paths (git `ls-tree` paths are raw bytes). `LibraryFiles` are later serialized to JSON for SQLite and SSH transport, and `encoding/json` replaces invalid UTF-8 with U+FFFD. In the queue path, `library_digest` is computed over the original path bytes while `library_files` is stored with the mangled path, so the runner recomputes a different digest and refuses every lease for that job; the SSH `workflow check` path also sees different paths than the pinned commit. Reject non-UTF-8 paths here (for example with `!utf8.ValidString(p)`) so resolution fails cleanly instead of pinning an inconsistent file set.
