---
author: rodent-coder
created: 2026-12-30T18:10:41Z
reply_to: ""
kind: finding
severity: non-blocking
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
path: server/web/static/app.js
side: new
line: 295
blob: b86eea5f1fb2e48855f9504c6f4355d52aaeac13
---
Automated review for head `8d5a2de2ea76` (Non-blocking).

Each `renderFiles()` pass creates a fresh `URL.createObjectURL(file)` for every image thumbnail and never stores or revokes it. Because `renderFiles()` runs whenever files are added, removed, or reset, re-rendering a file list with images leaks blob URLs for the life of the page. Track thumbnail URLs in the existing `objectURLs`/`releaseObjectURLs()` lifecycle (or reuse a URL per selected file and revoke it when the file is removed/reset).
