---
author: rodent-coder
created: 2026-12-30T17:54:14Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/static/app.js
side: new
line: 493
blob: a007abe95077fea9c71adacd515851443eec579a
---
Automated review for head `7a48a4697b39` (Non-blocking).

Resetting an editor while Preview is active leaves the discarded text on screen. The `reset` event fires before the browser resets the textarea, so `renderPreview()` here reads the pre-reset value. After `closeEdit()` or reply Cancel overwrites `textarea.value`, only an `input` event is dispatched, which sets `stale` but does not re-render the preview. Because `mode` remains `preview`, reopening Edit or Reply shows the old preview while the textarea holds the restored or empty value. Reset to Write mode and refresh the preview after the reset default action / restored value.
