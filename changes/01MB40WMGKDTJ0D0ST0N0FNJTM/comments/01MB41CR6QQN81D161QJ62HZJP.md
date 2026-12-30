---
author: rodent-coder
created: 2026-12-30T17:53:59Z
reply_to: ""
kind: finding
severity: blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/static/app.js
side: new
line: 1273
blob: a007abe95077fea9c71adacd515851443eec579a
---
Automated review for head `7a48a4697b39` (Blocking).

Escape inside a reply's Markdown help dialog discards the draft. The dialog is rendered inside `[data-comment-reply]`, so the Escape keydown bubbles here and calls `cancel.click()`, resetting the form and hiding the composer while the user only meant to close help. The edit-form Escape branch at line 1604 has the same problem. Ignore Escape when the target is inside an open `<dialog>` / `[data-md-help-dialog]`, or close the dialog first.
