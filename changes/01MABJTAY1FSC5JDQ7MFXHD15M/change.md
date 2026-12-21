---
title: "Use a shared confirmation dialog for destructive forms"
state: merged
author: keenan
base: main
head: a5e2d564f3b44e9ed6f0af41291078e097dc58e1
head_ref: 548-confirm-dialog
closes:
  - 01MABJHZ81SWEMW1T3GQT201JV
created: 2026-12-21T05:57:29Z
merged_base: 5bfc771332c737db857eb5fd8e76d6e4d26a8ef4
merged_head: f8d7a52e08339142d309b4ee1ca5a6e5cc174944
merged_by: keenan
merged_at: 2026-12-21T06:47:08Z
---
Every form with data-confirm now opens one themed dialog instead of window.confirm. The dialog shows the form's consequence text and verb, focuses Cancel first, closes on Escape, and restores focus on cancel. Browsers without dialog support keep the native confirm fallback, and the form still submits normally without JavaScript.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
