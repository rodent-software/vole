---
title: "Use a shared confirmation dialog for destructive forms"
state: open
author: keenan
base: main
head: a5e2d564f3b44e9ed6f0af41291078e097dc58e1
head_ref: 548-confirm-dialog
closes:
  - 01MABJHZ81SWEMW1T3GQT201JV
created: 2026-12-21T05:57:29Z
---
Every form with data-confirm now opens one themed dialog instead of window.confirm. The dialog shows the form's consequence text and verb, focuses Cancel first, closes on Escape, and restores focus on cancel. Browsers without dialog support keep the native confirm fallback, and the form still submits normally without JavaScript.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
