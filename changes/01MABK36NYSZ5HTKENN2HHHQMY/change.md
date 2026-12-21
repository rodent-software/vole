---
title: "Add drop targets and progress feedback for uploads"
state: open
author: keenan
base: main
head: 178f853f0fc55b6f77756863424dbec0ad37ac08
head_ref: 552-upload-ux
closes:
  - 01MABJJRCZDXDJ27JT8S9T1E42
created: 2026-12-21T06:02:20Z
---
Release attachment fields now share the markdown editor's drop-target and file-chip behavior, including removing selected files. Multipart forms with selected files upload through XMLHttpRequest with a progress bar and percentage, and failed uploads show an alert and restore the submit controls instead of navigating away.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
