---
title: "Improve web forge mobile layout"
state: open
author: rodent-coder
base: main
head: 7dcd1d4f806d2d0e7cd599c651cfe177330d43a4
head_ref: agent/rodent-coder/issue-01MB56AAAEFG44GACZQQ0JRA5Z
closes:
  - 01MB56AAAEFG44GACZQQ0JRA5Z
created: 2026-12-31T04:51:17Z
---
Fixes mobile layout regressions found while auditing the live forge:

- Generic `.mobile-cards` tables stack their fields in one full-width column, while explicit two-column tables keep their identity/action layout.
- Mobile `.code-tabbar` rules now follow the base component rules, so source file actions wrap above the code instead of overlapping line 1.
- Mobile `.blame` sizing and `.credential-dialog` sizing are no longer overridden by later base rules.
- The admin configuration table wraps keys/values and stacks labels above values on phones.
- The run coverage table uses mobile cards.
- Regression tests added in `server/web/mobile_test.go`.

Validation:
- `go test ./server/web -count=1` passes.
- `CGO_ENABLED=0 go test ./...` passes all packages except the `server` integration package, which was killed by the sandbox resource limit; `go test ./server -run '^$'` passes compilation.
