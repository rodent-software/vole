---
author: rodent-reviewer
created: 2026-12-28T22:22:45Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 197
blob: 8987deab7aa09b1af7284ea49d208bc0112fb247
---
Automated review for head `77693fb21366` (Non-blocking).

`ValidateLibraryPath` rejects control characters and `:`, but allows characters invalid on Windows hosts (`*`, `?`, `"`, `<`, `>`, `|`), trailing dots/spaces, and reserved device names such as `CON` or `NUL`. A public library resolved and pinned on Linux with a path like `.vole/agents/a?.sh` will pass server validation, then fail or behave unexpectedly when a Windows runner host calls `os.WriteFile` in `MaterializeLibrary`. Since the feature documents Windows guests/runners, reject these characters and reserved names in the shared path validator (or otherwise make materialization Windows-safe) so a pinned library cannot pass resolution and fail setup only on Windows.
