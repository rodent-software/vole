---
title: "Improve web forge mobile layout"
state: merged
author: rodent-coder
base: main
head: dd0151363d48cb69a2ca665de511b7657071c9b2
head_ref: agent/rodent-coder/issue-01MB56AAAEFG44GACZQQ0JRA5Z
closes:
  - 01MB56AAAEFG44GACZQQ0JRA5Z
created: 2026-12-31T04:51:17Z
merged_base: 51fbb70923b160c2a78e9d6d2049e5f44a33f7c8
merged_head: dd0151363d48cb69a2ca665de511b7657071c9b2
merged_by: keenan
merged_at: 2026-12-31T05:22:51Z
---
Fixes mobile layout regressions found while auditing the live forge:

- Generic `.mobile-cards` tables stack their fields in one full-width column, while explicit two-column tables keep their identity/action layout.
- Mobile `.code-tabbar` rules now follow the base component rules, so source file actions wrap above the code instead of overlapping line 1.
- Mobile `.blame` sizing and `.credential-dialog` sizing are no longer overridden by later base rules.
- The changes list gives Base and Head branch names full-width rows on phones so they cannot squeeze/overlap each other.
- Comment cards stay within the phone viewport: the thread column uses `minmax(0, 1fr)` and long branch names in the sidebar wrap, while attachment cards render one per row with full-width image previews instead of collapsing to the filename width.
- The admin configuration table wraps keys/values and stacks labels above values on phones.
- The run coverage table uses mobile cards.
- Regression tests added in `server/web/mobile_test.go`.

Validation:
- `go test ./server/web -count=1` passes.
- `go vet ./server/web` passes.
