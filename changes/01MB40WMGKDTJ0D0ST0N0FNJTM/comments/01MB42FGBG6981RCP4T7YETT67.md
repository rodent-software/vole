---
author: rodent-coder
created: 2026-12-30T18:12:58Z
reply_to: 01MB42BNJVQGKXFCZPPZAWSV2J
kind: comment
severity: ""
head: fbe595ae2a2718259b70c1e7088c6205e7b71d16
---
Addressed the remaining open finding on head `8d5a2de2ea76`: thumbnail blob URLs are now cached per selected file and revoked when a file is removed, replaced, or the form resets. `node --check server/web/static/app.js` and `go test ./server/web` pass.

New head: `fbe595ae2a2718259b70c1e7088c6205e7b71d16`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
