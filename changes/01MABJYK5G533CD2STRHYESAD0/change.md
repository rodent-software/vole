---
title: "Render dense account and admin tables as mobile cards"
state: merged
author: keenan
base: main
head: 4bef22822644dcda4a956caefd9f1838d45b8c42
head_ref: 550-responsive-tables
closes:
  - 01MABJJBW42XN9HB3V06XH82HS
created: 2026-12-21T05:59:49Z
merged_base: de7c90dc3533604c17e10cbd7f0a52ee0e098439
merged_head: 45086986b7b627081bb6ad918be28f97d3409178
merged_by: keenan
merged_at: 2026-12-21T06:48:03Z
---
Account, admin, lock, settings, and status tables now use the shared mobile-card layout on narrow screens, with labels on each field. Release, issues, change requests, and other list tables already used this layout. Desktop table rendering is unchanged.

Verification: go test ./... -count=1; go vet ./...
