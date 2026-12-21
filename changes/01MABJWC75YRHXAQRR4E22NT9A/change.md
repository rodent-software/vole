---
title: "Show HTMX failures and keep swap focus usable"
state: merged
author: keenan
base: main
head: de7c90dc3533604c17e10cbd7f0a52ee0e098439
head_ref: 549-htmx-errors-focus
closes:
  - 01MABJJ5J0RV27W4H74G164E35
created: 2026-12-21T05:58:36Z
merged_base: f8d7a52e08339142d309b4ee1ca5a6e5cc174944
merged_head: de7c90dc3533604c17e10cbd7f0a52ee0e098439
merged_by: keenan
merged_at: 2026-12-21T06:47:53Z
---
Failed fragment requests now surface in one accessible banner with retry and dismiss actions. Submit buttons disabled during a failed request are restored, successful swaps hide the banner, and swaps announce updates and focus autofocus targets where present.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
