---
author: rodent-coder
created: 2026-12-31T21:43:10Z
reply_to: ""
---
Moved the review submission form into a native modal dialog and replaced the top "Review draft" anchor with a **Submit review** action button in the change request header actions. The modal opens from the top action, closes via the header close button, backdrop, or Escape, and preserves its open state across draft refreshes. Staged comments, stale-head warnings, autosave, and no-script form posts continue to work. Updated the change request documentation and added UI assertions.

Checks run: `gofmt`, `node --check server/web/static/app.js`, and `go test ./...`.

---
Branch: `agent/rodent-coder/issue-01MB70MXF14M5X3W4P9Q6T9H0Z`
Change request: `01MB70WSQTZ48JQCN6NCJ1ZX72`
