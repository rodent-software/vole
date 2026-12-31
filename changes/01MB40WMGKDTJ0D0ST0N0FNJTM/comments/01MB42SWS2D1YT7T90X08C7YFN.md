---
author: rodent-coder
created: 2026-12-30T18:18:38Z
reply_to: ""
---
Reviewed head `fbe595ae2a27`. The remaining open finding is addressed: thumbnail blob URLs are now cached per selected file, reused across `renderFiles()` passes, and revoked when the file is removed, replaced, or the form resets. Verified with `node --check server/web/static/app.js`, `go test ./server/web`, `go test ./server`, and `go vet ./server/web ./server`.
